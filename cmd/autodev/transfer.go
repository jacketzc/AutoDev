package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Keep v1 JSON as the first line. Only a declared payload can follow it.
func controlLine(in *bufio.Reader) ([]byte, error) {
	line, err := in.ReadSlice('\n')
	if err != nil && err != io.EOF || len(bytes.TrimSuffix(line, []byte{'\n'})) > remoteLimit {
		return nil, errors.New("invalid control size")
	}
	return line, nil
}

func copyPayload(in *bufio.Reader, path string, size int64) error {
	if size < 0 || size > bundleLimit || size != 0 && path == "" {
		return errors.New("invalid bundle size")
	}
	if size > 0 {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.CopyN(f, in, size)
		if err = errors.Join(err, f.Close()); err != nil {
			return fmt.Errorf("incomplete bundle: %w", err)
		}
	}
	if _, err := in.ReadByte(); err != io.EOF {
		return errors.New("unexpected trailing payload")
	}
	return nil
}

func exchange(host string, q remoteRequest) (remoteResponse, error) {
	return exchangeData(context.Background(), host, q, nil, "")
}

func exchangeData(parent context.Context, host string, q remoteRequest, body io.Reader, download string) (remoteResponse, error) {
	var r remoteResponse
	if !hostAlias.MatchString(host) {
		return r, errors.New("invalid SSH Host")
	}
	q.Version = remoteProtocol
	data, err := json.Marshal(q)
	if err != nil || len(data) > remoteLimit {
		return r, errors.New("invalid or oversized request")
	}
	timeout := 45 * time.Second
	if body != nil || download != "" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-T", "--", host, "autodev", "_receive")
	cmd.Stdin = bytes.NewReader(data)
	if body != nil {
		cmd.Stdin = io.MultiReader(bytes.NewReader(append(data, '\n')), body)
	}
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = 2 * time.Second
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return r, err
	}
	if err = cmd.Start(); err != nil {
		return r, err
	}
	// A stuck peer must not hold the wait loop after cancellation.
	done := context.AfterFunc(ctx, func() { pipe.Close() })
	defer done()
	in := bufio.NewReaderSize(pipe, remoteLimit+2)
	line, err := controlLine(in)
	if err == nil && (json.Unmarshal(line, &r) != nil || r.Version != remoteProtocol || r.ID != q.ID || r.Key != q.Key ||
		r.Error == "" && (q.Action == "check" && r.Probe == nil || q.Action != "check" && r.Status == "")) {
		err = errors.New("incompatible or mismatched receiver response")
	}
	if err == nil {
		err = copyPayload(in, download, r.Size)
	}
	if err != nil {
		pipe.Close()
		cancel()
	}
	if waitErr := cmd.Wait(); waitErr != nil {
		return r, fmt.Errorf("SSH %s: %w", host, waitErr)
	}
	return r, err
}

const materialLimit = 32 << 20

type material struct {
	Name, Digest string
	Size         int
}

var materialName = regexp.MustCompile(`^[\pL\pN_][\pL\pN_. -]{0,127}$`)

func validMaterial(name string) bool {
	return materialName.MatchString(name) && filepath.IsLocal(name) && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ")
}

func selectMaterials(paths []string) ([]material, []byte, error) {
	if len(paths) == 0 {
		return nil, nil, nil
	}
	root, err := openUsageRoot(".")
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	seen := map[string]bool{}
	var list []material
	var data []byte
	for _, path := range paths {
		name := filepath.Base(path)
		key := strings.ToLower(name)
		if len(paths) > 64 || seen[key] || !validMaterial(name) || !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.Contains(path, ":") {
			return nil, nil, errors.New("unsafe attachment path")
		}
		seen[key] = true
		f, err := openUsagePath(root, path, false)
		if err != nil {
			return nil, nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(f, int64(materialLimit-len(data)+1)))
		f.Close()
		if err != nil || len(raw)+len(data) > materialLimit {
			return nil, nil, errors.New("unreadable or oversized attachments")
		}
		list = append(list, material{name, fmt.Sprintf("%x", sha256.Sum256(raw)), len(raw)})
		data = append(data, raw...)
	}
	return list, data, nil
}

func readMaterials(in io.Reader, files []material) ([][]byte, error) {
	var result [][]byte
	seen := map[string]bool{}
	left := materialLimit
	for _, m := range files {
		key := strings.ToLower(m.Name)
		if !validMaterial(m.Name) || seen[key] || m.Size < 0 || m.Size > left || len(files) > 64 {
			return nil, errors.New("unsafe attachment manifest")
		}
		seen[key] = true
		left -= m.Size
		data := make([]byte, m.Size)
		if _, err := io.ReadFull(in, data); err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != m.Digest {
			return nil, errors.New("incomplete or mismatched attachment")
		}
		result = append(result, data)
	}
	return result, nil
}

func saveMaterials(dir string, files []material, contents [][]byte) error {
	if len(files) == 0 {
		return nil
	}
	root := filepath.Join(dir, "materials")
	if err := os.Mkdir(root, 0700); err != nil {
		return err
	}
	for i, m := range files {
		f, err := os.OpenFile(filepath.Join(root, m.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(contents[i])
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// Negotiate in bounded pages, including repositories with a long divergent history.
func negotiate(host, tree string, q remoteRequest) (string, error) {
	for offset, page := 0, 64; ; offset, page = offset+page, 4096 {
		ids, err := git(tree, "rev-list", fmt.Sprintf("--max-count=%d", page), fmt.Sprintf("--skip=%d", offset), q.Base)
		if err != nil {
			return "", err
		}
		if ids == "" {
			break
		}
		offer := remoteRequest{Action: "common", Repo: q.Repo, ID: q.ID, Key: q.Key, Text: ids}
		r, err := exchange(host, offer)
		if err != nil {
			return "", err
		}
		if r.Error != "" {
			return "", errors.New(r.Error)
		}
		if r.Head != "" {
			if !fullCommit.MatchString(r.Head) || !strings.Contains("\n"+ids+"\n", "\n"+r.Head+"\n") {
				return "", errors.New("unoffered common commit")
			}
			return r.Head, nil
		}
		if len(strings.Fields(ids)) < page {
			break
		}
	}
	return "", errors.New("no common commit; supply shared Git history first")
}

func sendTask(host, tree string, q remoteRequest, materials []byte) (remoteResponse, error) {
	var r remoteResponse
	var body io.Reader
	if len(q.Files) > 0 {
		body = bytes.NewReader(materials)
	}
	if q.Base != "" {
		if repo, err := remoteRepo(tree); err != nil || repo != q.Repo || !exactCommit(tree, q.Base) {
			return r, errors.New("controller repository or commit changed")
		}
		common, err := negotiate(host, tree, q)
		if err != nil {
			return r, err
		}
		if common != q.Base {
			tmp, err := os.MkdirTemp("", "autodev-")
			if err != nil {
				return r, err
			}
			defer os.RemoveAll(tmp)
			path := filepath.Join(tmp, "send.bundle")
			if err := makeBundle(tree, q.Key, common, q.Base, path); err != nil {
				return r, err
			}
			f, err := os.Open(path)
			if err != nil {
				return r, err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return r, err
			}
			q.Size, q.Common = info.Size(), common
			body = io.MultiReader(bytes.NewReader(materials), f)
		}
	}
	return exchangeData(context.Background(), host, q, body, "")
}
