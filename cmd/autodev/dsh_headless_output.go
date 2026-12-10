package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func validDSHSessionID(id string) bool {
	return strings.HasPrefix(id, "session-") && threadID.MatchString(strings.TrimPrefix(id, "session-"))
}

// readDSHExecution checks the native stream. The Runner must also require
// exit status zero and no stop request before declaring success. A validated
// first session event can recover an interrupted execution with the same ID.
func readDSHExecution(path string, r Run) (id, final string, err error) {
	var last string
	return scanDSHExecution(path, r, &last)
}

func scanDSHExecution(path string, r Run, last *string) (id, final string, err error) {
	in, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer in.Close()
	tree, err := canonical(r.Tree)
	if err != nil {
		return "", "", err
	}

	var terminal bool
	reader := bufio.NewReaderSize(in, 4*1024*1024)
	for lineNo := 1; ; lineNo++ {
		line, readErr := reader.ReadSlice('\n')
		if errors.Is(readErr, io.EOF) && len(line) == 0 {
			break
		}
		if readErr != nil {
			return id, "", fmt.Errorf("incomplete DSH event on line %d: %w", lineNo, readErr)
		}
		event, err := dshJSONObject(line)
		if err != nil {
			return id, "", fmt.Errorf("invalid DSH event on line %d: %w", lineNo, err)
		}
		kind := dshJSONString(event["type"])
		if terminal {
			if kind == "session" || kind == "final" {
				return "", "", errors.New("conflicting DSH events after final")
			}
			return id, "", errors.New("DSH stream contains events after final")
		}
		if lineNo == 1 && kind != "session" {
			return "", "", errors.New("DSH stream must start with a native session event")
		}
		switch kind {
		case "session":
			session := dshJSONString(event["sessionId"])
			cwd := dshJSONString(event["cwd"])
			if id != "" || len(event) != 3 || !validDSHSessionID(session) || (r.Resume != "" && session != r.Resume) ||
				!filepath.IsAbs(cwd) || cwd != tree {
				return "", "", errors.New("DSH native session identity or worktree mismatch")
			}
			id = session
		case "final":
			if dshJSONString(event["sessionId"]) != id {
				return "", "", errors.New("DSH final native session ID mismatch")
			}
			*last = kind
			if len(event) != 4 {
				return id, "", errors.New("invalid DSH final event fields")
			}
			reason, err := dshJSONObject(event["reason"])
			if err != nil || dshJSONString(reason["kind"]) != "completed" || len(reason) != 1 {
				return id, "", errors.New("DSH final reason is not completed")
			}
			if raw := event["text"]; len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &final) != nil {
				return id, "", errors.New("DSH final text is missing or invalid")
			}
			terminal = true
		case "error":
			*last = kind
			return id, "", errors.New("DSH reported a native execution error")
		case "status", "text", "thinking", "tool_call", "tool_result":
			if value, exists := event["sessionId"]; exists && dshJSONString(value) != id {
				return "", "", errors.New("DSH event native session ID mismatch")
			}
			if kind == "tool_result" && event["error"] != nil {
				toolError, _ := dshJSONObject(event["error"])
				switch dshJSONString(toolError["code"]) {
				case "SANDBOX_UNAVAILABLE", "SANDBOX_PREPARATION_FAILED":
					*last = kind
					return id, "", errors.New("DSH tool isolation could not be enforced")
				}
			}
		default:
			return id, "", fmt.Errorf("unrecognized DSH event on line %d", lineNo)
		}
		*last = kind
	}
	if !terminal {
		return id, "", errors.New("DSH execution has no complete final event")
	}
	return id, final, nil
}

func dshJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, errors.New("expected a JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, errors.New("invalid JSON object key")
		}
		name, ok := key.(string)
		if !ok {
			return nil, errors.New("invalid JSON object key")
		}
		if _, exists := fields[name]; exists {
			return nil, errors.New("duplicate JSON object key")
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, errors.New("invalid JSON object value")
		}
		fields[name] = value
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil, errors.New("incomplete JSON object")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after JSON object")
	}
	return fields, nil
}

func dshJSONString(raw json.RawMessage) string {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

func parseDSHReview(final string) (*Review, error) {
	fields, err := dshJSONObject([]byte(final))
	if err != nil {
		return nil, err
	}
	if len(fields) != 3 {
		return nil, errors.New("review must contain only verdict, findings, and verification")
	}
	r := Review{
		Verdict:      dshJSONString(fields["verdict"]),
		Verification: dshJSONString(fields["verification"]),
	}
	switch r.Verdict {
	case "PASS", "PASS_WITH_NOTES", "CHANGES_REQUIRED", "NEEDS_HUMAN", "BLOCKED":
	default:
		return nil, errors.New("invalid review verdict")
	}
	var findings []json.RawMessage
	if err := json.Unmarshal(fields["findings"], &findings); err != nil || findings == nil || strings.TrimSpace(r.Verification) == "" {
		return nil, errors.New("review verification or findings missing")
	}
	if r.Verdict == "CHANGES_REQUIRED" && len(findings) == 0 {
		return nil, errors.New("changes required without findings")
	}
	r.Findings = make([]Finding, 0, len(findings))
	for _, raw := range findings {
		fields, err := dshJSONObject(raw)
		if err != nil {
			return nil, err
		}
		if len(fields) != 3 {
			return nil, errors.New("finding must contain only severity, summary, and evidence")
		}
		f := Finding{
			Severity: dshJSONString(fields["severity"]),
			Summary:  dshJSONString(fields["summary"]),
			Evidence: dshJSONString(fields["evidence"]),
		}
		switch f.Severity {
		case "critical", "major":
			if r.Verdict == "PASS" || r.Verdict == "PASS_WITH_NOTES" {
				return nil, errors.New("passing review contains serious findings")
			}
		case "minor", "suggestion":
		default:
			return nil, errors.New("invalid finding severity")
		}
		if strings.TrimSpace(f.Summary) == "" || strings.TrimSpace(f.Evidence) == "" {
			return nil, errors.New("finding lacks summary or evidence")
		}
		r.Findings = append(r.Findings, f)
	}
	return &r, nil
}
