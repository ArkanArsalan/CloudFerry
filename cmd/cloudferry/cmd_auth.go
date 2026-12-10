package main

import (
	"fmt"
	"io"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

const authSynopsis = "cloudferry auth status [--config file] [pair]"

// authLine describes the sign-in of one pair from its state file.
func authLine(p config.Pair, st pairState, now time.Time) string {
	state := "ok"
	if st.Status != nil && st.Status.State == syncer.StateAuthRequired {
		state = "sign-in required (" + authHelp(p) + ")"
	}
	age := "no sign-in confirmed yet"
	if d := authAgeDays(st.authOK(), now); d != nil {
		age = fmt.Sprintf("last confirmed %d day(s) ago", *d)
		if _, expiring := authExpiring(p.Provider, st.authOK(), now); expiring && state == "ok" {
			state = "may expire soon"
		}
	}
	return fmt.Sprintf("%s: %s, %s", p.Name, state, age)
}

func cmdAuth(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "status" {
		fmt.Fprintf(stderr, "cloudferry auth: expected \"status\"\nUsage: %s\n", authSynopsis)
		return 2
	}
	fs, cfgFlag := cmdFlags("auth status")
	rest, code, done := parseArgs(fs, "auth status", authSynopsis, args[1:], 0, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("auth status", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	pairs := s.cfg.Pairs
	if len(rest) == 1 {
		p, err := s.pair(rest[0])
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry auth status: %v\n", err)
			return 1
		}
		pairs = []config.Pair{p}
	}
	for _, p := range pairs {
		st, err := readState(s.paths(p.Name).State)
		if err != nil {
			fmt.Fprintf(stdout, "%s: state file problem: %v\n", p.Name, err)
			continue
		}
		fmt.Fprintln(stdout, authLine(p, st, time.Now()))
	}
	return 0
}
