package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopReport(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	repo := t.TempDir()
	dshTestGit(t, repo, "init", "-b", "main")
	dshTestGit(t, repo, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "base")
	project, err := projectAt(repo)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := Session{Version: 4, ID: filepath.Base(dir), Project: project, Agent: codexAgent, StartDir: repo}
	if err := initializeSession(dir, s); err != nil {
		t.Fatal(err)
	}
	tree, err := treeID(repo, project.Base)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "delegations", "demo")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		outcome string
		exit    int
		want    string
	}{
		{"failed", 1, "FAIL"}, {"blocked", 1, "FAIL"}, {"blocked", 0, "PENDING"}, {"done", 0, "PASS"},
	} {
		t.Run(tc.outcome+"-"+tc.want, func(t *testing.T) {
			r := remoteResponse{ID: "demo", Key: "key", Session: "remote", Run: newID(), Mode: "verify", Status: "finished", Outcome: tc.outcome, Base: project.Base, Head: project.Base, Tree: tree, Message: strings.ToUpper(tc.outcome) + "\nfixture"}
			code := tc.exit
			e := desktopEvidence{Run: "ui-" + newID(), Proxy: r.Run, Commit: r.Head, Tree: tree, Scope: "ui", Conclusion: "PASS", Exit: &code}
			if code != 0 {
				e.Conclusion = "FAIL"
			}
			d := delegation{Host: "target", Connection: "online", Task: remoteRequest{ID: r.ID, Key: r.Key}, Last: r}
			d.recordDesktop(e)
			save := func() {
				if err := writeJSON(filepath.Join(root, "state.json"), d); err != nil {
					t.Fatal(err)
				}
			}
			check := func(want string) {
				t.Helper()
				report := sessionReport(dir, s, nil, project.Base)
				count := 0
				for _, c := range report.Checks {
					if c.Check == "desktop ui" && strings.HasSuffix(c.Evidence, "/"+e.Run) {
						count++
						if c.Conclusion != want {
							t.Errorf("want %s, got %+v", want, c)
						}
					}
				}
				if count != 1 {
					t.Errorf("expected one terminal row for %s, got %+v", e.Run, report.Checks)
				}
			}
			save()
			check(tc.want)
			proxy := sessionReport(dir, s, nil, project.Base).Checks[1]
			if proxy.Check != "verify Proxy" || (proxy.Conclusion == "FAIL") != (tc.outcome == "failed") || proxy.Conclusion == "PASS" {
				t.Errorf("unexpected Proxy result: %+v", proxy)
			}
			d.Connection = "offline"
			save()
			check("PENDING")
			d.Connection = "online"
			d.Desktop.Exit = nil
			save()
			check("PENDING")
			d.Desktop.Exit = &code
			d.Last.Dirty = true
			save()
			check("PENDING")
			d.Last.Dirty = false
			for _, change := range []func(*delegation){
				func(d *delegation) { d.Pending = &remoteRequest{Action: "stop"} },
				func(d *delegation) { d.Last.Intent, d.Last.Stopped = "cancel", true },
				func(d *delegation) { d.Last.Status = "interrupted" },
				func(d *delegation) { d.Last.Tree = "different" },
				func(d *delegation) { d.Last.Run = newID() },
			} {
				altered := d
				change(&altered)
				lines := altered.desktopChecks(project.Base, tree, altered.Pending == nil)
				if len(lines) != 1 || lines[0].Conclusion != "PENDING" {
					t.Errorf("unreconciled desktop evidence: %+v", lines)
				}
			}
			save()
			// A new denied request must not replace the completed Run.
			paused := s
			paused.Intent = "pause"
			for i := 0; i < 2; i++ {
				if err := controlDesktop(dir, paused, []string{"demo", "ui", "later"}); err != nil {
					t.Fatal(err)
				}
				check(tc.want)
			}
			// The Proxy's grant and current desktop slot do not follow a reply.
			// A verified failure on this candidate still belongs in Checks.
			if tc.want == "FAIL" {
				d, err = readDelegation(dir, r.ID)
				if err != nil {
					t.Fatal(err)
				}
				next := r
				zero := 0
				next.Run, next.Check, next.Outcome, next.Message, next.Exit = newID(), "test", "done", "", &zero
				d.record(next)
				save()
				check("FAIL")
				next.Run, next.Check = newID(), ""
				d.record(next)
				if d.Desktop != nil || d.DesktopResults != nil {
					t.Fatal("inherited desktop state from another Proxy")
				}
				save()
				check("FAIL")
			}
		})
	}
}
