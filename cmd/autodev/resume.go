package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func resumeCommand(args []string) error {
	f := flags("resume")
	all := f.Bool("all", false, "")
	recoverMode := f.Bool("recover", false, "")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 || (!*all && os.Getenv("AUTODEV_SESSION") != "") {
		dir, s, err := chooseSession(f.Args())
		if err != nil {
			return err
		}
		return proxy(dir, s, *recoverMode)
	}

	p := setupPrompt{bufio.NewReader(os.Stdin), os.Stderr}
	var s Session
	var err error
	if terminal(os.Stdin) && terminal(os.Stderr) {
		s, err = pickResumeSession(p, *all)
	} else {
		s, err = selectResumeSession(p, *all)
	}
	if errors.Is(err, errSetupCancelled) {
		fmt.Fprintln(os.Stderr, "\nResume cancelled.")
		return nil
	}
	if err != nil {
		return err
	}
	return proxy(filepath.Join(storage(), s.ID), s, *recoverMode)
}

func pickResumeSession(p setupPrompt, all bool) (Session, error) {
	for {
		scope := "Current directory or repository"
		switchTo := "all AutoDev sessions"
		if all {
			scope = "All AutoDev sessions"
			switchTo = "current directory or repository"
		}
		fmt.Fprintf(p.output, "\nResume · %s\n", scope)
		sessions, err := resumeSessions(all)
		switch {
		case err != nil:
			fmt.Fprintln(p.output, err)
		case len(sessions) == 0:
			fmt.Fprintln(p.output, "No sessions in this view.")
		default:
			printResumeSessions(p.output, sessions)
		}
		fmt.Fprintf(p.output, "Enter a session number or full ID, 'a' to show %s, or 'q' to cancel.\n", switchTo)
		var index int
		choice, err := p.ask("Selection", "", func(value string) bool {
			index = resumeSessionIndex(sessions, value)
			return value == "a" || value == "q" || index >= 0
		})
		if err != nil {
			return Session{}, err
		}
		switch choice {
		case "a":
			all = !all
		case "q":
			return Session{}, errSetupCancelled
		default:
			return sessions[index], nil
		}
	}
}

func selectResumeSession(p setupPrompt, all bool) (Session, error) {
	sessions, err := resumeSessions(all)
	if err != nil {
		return Session{}, err
	}
	if len(sessions) == 0 {
		if all {
			return Session{}, errors.New("no saved AutoDev sessions")
		}
		return Session{}, errors.New("no AutoDev session for this directory or repository; use autodev resume --all")
	}
	if len(sessions) == 1 && !all {
		return sessions[0], nil
	}
	printResumeSessions(p.output, sessions)
	fmt.Fprint(p.output, "Resume which session (number or full ID)? ")
	line, err := p.input.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return Session{}, err
	}
	index := resumeSessionIndex(sessions, strings.TrimSpace(line))
	if index < 0 {
		return Session{}, errors.New("select a session by number or full ID from the list")
	}
	return sessions[index], nil
}

func resumeSessionIndex(sessions []Session, value string) int {
	for i := range sessions {
		if value == sessions[i].ID || value == strconv.Itoa(i+1) {
			return i
		}
	}
	return -1
}

func resumeSessions(all bool) ([]Session, error) {
	var sessions []Session
	var err error
	if all {
		sessions, err = loadSessions(sessionID, storedSessionIDs)
	} else {
		sessions, err = matching()
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].Created.After(sessions[j].Created) })
	return sessions, err
}

func printResumeSessions(output io.Writer, sessions []Session) {
	for i, s := range sessions {
		path := s.StartDir
		if s.Project.Path != "" {
			path = s.Project.Path
		}
		status := proxyStatus(filepath.Join(storage(), s.ID))
		fmt.Fprintf(output, "  %d. %s  %s  %s  %s  %q\n", i+1, s.ID, s.Agent, status, s.Created.Local().Format(time.DateTime), path)
	}
}
