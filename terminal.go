package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"unicode"
)

func terminalState() (string, bool) {
	cmd := exec.Command("stty", "-g")
	cmd.Stdin = os.Stdin
	output, err := cmd.Output()
	return strings.TrimSpace(string(output)), err == nil
}

func setTerminalMode(state string, afterRestore func(), args ...string) (func(), error) {
	set := func(args ...string) error {
		cmd := exec.Command("stty", args...)
		cmd.Stdin = os.Stdin
		return cmd.Run()
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if err := set(args...); err != nil {
		signal.Stop(signals)
		return nil, fmt.Errorf("Set terminal mode: %w", err)
	}
	done := make(chan struct{})
	restored := make(chan struct{})
	go func() {
		defer close(restored)
		var received os.Signal
		select {
		case received = <-signals:
		case <-done:
		}
		_ = set(state)
		if afterRestore != nil {
			afterRestore()
		}
		if received != nil {
			signal.Stop(signals)
			if received == syscall.SIGTERM {
				os.Exit(143)
			}
			os.Exit(130)
		}
	}()
	return func() {
		close(done)
		<-restored
		signal.Stop(signals)
	}, nil
}

func printProfiles(profiles []profile, showPort bool) {
	writer := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	group := ""
	for i, item := range profiles {
		if item.groupName() != group {
			_ = writer.Flush()
			group = item.groupName()
			fmt.Printf("[%s]\n", group)
		}
		if showPort {
			fmt.Fprintf(writer, "%d.\t%s\t%s\n", i+1, item.Name, item.endpoint())
		} else {
			fmt.Fprintf(writer, "%d.\t%s\t%s@%s\n", i+1, item.Name, item.User, item.Host)
		}
	}
	_ = writer.Flush()
}

func selectProfile(reader *bufio.Reader, profiles []profile, action string) (int, error) {
	state, interactive := terminalState()
	output, err := os.Stderr.Stat()
	if !interactive || err != nil || output.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "dumb" {
		printProfiles(profiles, true)
		value, err := prompt(reader, fmt.Sprintf("Select a profile to %s by number (Enter to quit)", action))
		if err != nil || value == "" {
			return -1, err
		}
		number, err := strconv.Atoi(value)
		if err != nil || number < 1 || number > len(profiles) {
			return -1, errors.New("Invalid profile number")
		}
		return number - 1, nil
	}

	showCursor := func() { fmt.Fprint(os.Stderr, "\x1b[?25h") }
	restore, err := setTerminalMode(state, showCursor, "-echo", "-icanon", "min", "1", "time", "0")
	if err != nil {
		return -1, err
	}
	defer restore()
	fmt.Fprint(os.Stderr, "\x1b[?25l")
	fmt.Fprintf(os.Stderr, "Select an SSH profile to %s (Up/Down, Enter, / to filter, q to quit)\n", action)
	selected, first := 0, 0
	const pageSize = 8
	var query []rune
	searching := false
	matches := matchingProfiles(profiles, "")
	writer := tabwriter.NewWriter(os.Stderr, 0, 0, 2, ' ', 0)
	for {
		group := ""
		renderedRows := 0
		if searching {
			fmt.Fprintf(os.Stderr, "Filter (Ctrl+U to clear): %s\n", string(query))
			renderedRows++
		}
		if len(matches) == 0 {
			fmt.Fprintln(os.Stderr, "No matching profiles")
			renderedRows++
		}
		rows := min(len(matches), pageSize)
		for i, index := range matches[first : first+rows] {
			item := profiles[index]
			if item.groupName() != group {
				_ = writer.Flush()
				group = item.groupName()
				fmt.Fprintf(os.Stderr, "\r[%s]\n", group)
				renderedRows++
			}
			marker := " "
			if first+i == selected {
				marker = ">"
			}
			fmt.Fprintf(writer, "\r%s %d.\t%s\t%s@%s\n", marker, index+1, item.Name, item.User, item.Host)
			renderedRows++
		}
		_ = writer.Flush()

		key, _, err := reader.ReadRune()
		if err != nil {
			return -1, err
		}
		switch {
		case key == '\r' || key == '\n':
			if len(matches) > 0 {
				return matches[selected], nil
			}
		case key == 4 || (key == 'q' && !searching):
			return -1, nil
		case key == 27:
			prefix, err := reader.ReadByte()
			if err != nil {
				return -1, err
			}
			if prefix == '[' || prefix == 'O' {
				direction, err := reader.ReadByte()
				if err != nil {
					return -1, err
				}
				switch direction {
				case 'A':
					selected = max(0, selected-1)
				case 'B':
					selected = max(0, min(len(matches)-1, selected+1))
				}
			}
		case key == 21:
			searching, query = false, nil
		case !searching && key == '/':
			searching = true
		case searching && (key == 8 || key == 127):
			if len(query) > 0 {
				query = query[:len(query)-1]
			}
		case searching && unicode.IsPrint(key):
			query = append(query, key)
		}

		if key != 27 {
			matches = matchingProfiles(profiles, string(query))
			selected, first = 0, 0
			rows = min(len(matches), pageSize)
		}
		first = min(first, selected)
		first = max(first, selected-max(1, rows)+1)
		fmt.Fprintf(os.Stderr, "\x1b[%dA\r\x1b[J", renderedRows)
	}
}

func matchingProfiles(profiles []profile, query string) []int {
	query = strings.ToLower(strings.TrimSpace(query))
	var matches []int
	for i, item := range profiles {
		for _, field := range []string{item.Name, item.groupName(), item.Host, item.User} {
			if strings.Contains(strings.ToLower(field), query) {
				matches = append(matches, i)
				break
			}
		}
	}
	return matches
}
