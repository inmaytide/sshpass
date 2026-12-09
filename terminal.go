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
)

func terminalState() (string, bool) {
	cmd := exec.Command("stty", "-g")
	cmd.Stdin = os.Stdin
	output, err := cmd.Output()
	return strings.TrimSpace(string(output)), err == nil
}

func setTerminalMode(state string, args ...string) (func(), error) {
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
		select {
		case received := <-signals:
			_ = set(state)
			signal.Stop(signals)
			if received == syscall.SIGTERM {
				os.Exit(143)
			}
			os.Exit(130)
		case <-done:
			_ = set(state)
		}
	}()
	return func() {
		close(done)
		<-restored
		signal.Stop(signals)
	}, nil
}

func printProfiles(profiles []profile) {
	for i, item := range profiles {
		fmt.Printf("%d. %s  %s\n", i+1, item.Name, item.endpoint())
	}
}

func selectProfile(reader *bufio.Reader, profiles []profile, action string) (int, error) {
	state, interactive := terminalState()
	output, err := os.Stderr.Stat()
	if !interactive || err != nil || output.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "dumb" {
		printProfiles(profiles)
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

	restore, err := setTerminalMode(state, "-echo", "-icanon", "min", "1", "time", "0")
	if err != nil {
		return -1, err
	}
	defer restore()
	fmt.Fprintf(os.Stderr, "Select an SSH profile to %s (Up/Down, Enter to select, q to quit)\n", action)
	selected, first := 0, 0
	const pageSize = 8
	rows := min(len(profiles), pageSize)
	for {
		for i, item := range profiles[first : first+rows] {
			marker := " "
			if first+i == selected {
				marker = ">"
			}
			fmt.Fprintf(os.Stderr, "\r\x1b[2K%s %d. %s  %s\n", marker, first+i+1, item.Name, item.endpoint())
		}
		for {
			key, err := reader.ReadByte()
			if err != nil {
				return -1, err
			}
			switch key {
			case '\r', '\n':
				return selected, nil
			case 'q', 4:
				return -1, nil
			case 27:
				prefix, err := reader.ReadByte()
				if err != nil {
					return -1, err
				}
				if prefix != '[' && prefix != 'O' {
					continue
				}
				direction, err := reader.ReadByte()
				if err != nil {
					return -1, err
				}
				switch direction {
				case 'A':
					selected = max(0, selected-1)
				case 'B':
					selected = min(len(profiles)-1, selected+1)
				default:
					continue
				}
			default:
				continue
			}
			break
		}
		first = min(first, selected)
		first = max(first, selected-rows+1)
		fmt.Fprintf(os.Stderr, "\x1b[%dA", rows)
	}
}
