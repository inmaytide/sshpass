package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type profile struct {
	Name       string `json:"name"`
	Group      string `json:"group,omitempty"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
}

const (
	askpassProfile  = "SSHPASS_INTERNAL_PROFILE"
	askpassGroup    = "SSHPASS_INTERNAL_GROUP"
	askpassEndpoint = "SSHPASS_INTERNAL_ENDPOINT"
)

func (item profile) groupName() string {
	if name := strings.TrimSpace(item.Group); name != "" {
		return name
	}
	return "default"
}

func (item profile) matchesGroup(query string) bool {
	return query == "" || strings.Contains(strings.ToLower(item.groupName()), strings.ToLower(query))
}

func (item profile) endpoint() string {
	return fmt.Sprintf("%s@%s:%d", item.User, item.Host, item.Port)
}

var validHost = regexp.MustCompile(`^[a-zA-Z0-9_:.%\-]+$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() > 0 {
			os.Exit(status.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if name := os.Getenv(askpassProfile); name != "" {
		if len(args) != 1 || !strings.HasSuffix(args[0], "'s password: ") {
			return errors.New("Unsupported SSH prompt")
		}
		path, err := configPath()
		if err != nil {
			return err
		}
		store, err := openStore(path)
		if err != nil {
			return err
		}
		defer store.Close()
		profiles, err := store.search(name, false)
		if err != nil {
			return err
		}
		index := findInGroup(profiles, name, os.Getenv(askpassGroup))
		if index < 0 {
			return errors.New("SSH profile no longer exists")
		}
		item := profiles[index]
		if item.PrivateKey != "" || item.endpoint() != os.Getenv(askpassEndpoint) {
			return errors.New("SSH profile endpoint or authentication method has changed")
		}
		if err := store.decrypt(&item); err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, item.Password)
		return err
	}

	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println("Usage: sshpass [-g GROUP] [list | add NAME | edit [NAME] | delete [NAME]]")
		fmt.Println("       sshpass [-g GROUP] [-c [NAME/IP [[-t] COMMAND]] | -l | -a NAME | -e [NAME/IP] | -d [NAME/IP]]")
		return nil
	}
	command, name := "", ""
	var remoteCommand string
	var tty bool
	group := ""
	if index := slices.Index(args, "-g"); index >= 0 {
		if index+1 == len(args) {
			return errors.New("Specify a group with -g GROUP")
		}
		group = strings.TrimSpace(args[index+1])
		if group == "" || group == "-g" || strings.ContainsAny(args[index+1], "\r\n\t\x00\x1b") {
			return errors.New("Specify a valid group with -g GROUP")
		}
		args = slices.Delete(slices.Clone(args), index, index+2)
		if slices.Contains(args, "-g") {
			return errors.New("Specify -g GROUP only once")
		}
	}
	if len(args) > 0 {
		command = args[0]
	}
	matchIP := false
	switch command {
	case "-c":
		if len(args) == 1 {
			command = ""
			break
		}
		command, matchIP = "connect", true
	case "-l":
		command = "list"
	case "-a":
		command = "add"
	case "-e":
		command, matchIP = "edit", true
	case "-d":
		command, matchIP = "delete", true
	case "connect":
		return errors.New("Unknown command. Run sshpass --help for usage.")
	}
	switch command {
	case "", "list":
		if len(args) > 1 {
			return errors.New("Usage: sshpass [-g GROUP] [list]")
		}
	case "add", "edit", "delete", "connect":
		target := "NAME"
		if matchIP {
			target = "NAME/IP"
		}
		if command == "connect" {
			target += " [[-t] COMMAND]"
		}
		optional := command == "edit" || command == "delete"
		if optional {
			target = "[" + target + "]"
		}
		usage := fmt.Errorf("Usage: sshpass [-g GROUP] %s %s", args[0], target)
		if command == "connect" && len(args) > 2 {
			switch {
			case len(args) == 3 && args[2] != "-t":
				remoteCommand = args[2]
			case len(args) == 4 && args[2] == "-t":
				tty, remoteCommand = true, args[3]
			default:
				return usage
			}
			if strings.TrimSpace(remoteCommand) == "" {
				return usage
			}
			args = args[:2]
		}
		switch {
		case len(args) == 1 && optional:
		case len(args) == 2:
			name = args[1]
			if name == "" || strings.ContainsAny(name, "\r\n\t") {
				return usage
			}
		default:
			return usage
		}
	default:
		return errors.New("Unknown command. Run sshpass --help for usage.")
	}

	path, err := configPath()
	if err != nil {
		return err
	}
	store, err := openStore(path)
	if err != nil {
		return err
	}
	defer store.Close()
	var profiles []profile
	if command != "add" {
		profiles, err = store.search(name, matchIP)
		if err != nil {
			return err
		}
	}
	if group != "" && name == "" {
		profiles = slices.DeleteFunc(profiles, func(item profile) bool {
			return !item.matchesGroup(group)
		})
	}
	if command != "connect" {
		slices.SortStableFunc(profiles, func(a, b profile) int {
			return strings.Compare(a.groupName(), b.groupName())
		})
	}
	reader := bufio.NewReader(os.Stdin)
	if name == "" && len(profiles) == 0 {
		if group != "" {
			fmt.Printf("No SSH profiles in group %q.\n", group)
		} else {
			fmt.Println("No SSH profiles. Run sshpass add NAME to create one.")
		}
		return nil
	}
	if command == "list" {
		printProfiles(profiles, false)
		return nil
	}

	item := profile{Name: name, Group: group, Port: 22}
	if command != "add" {
		candidates := profiles
		if name != "" {
			candidates = findTargetProfiles(profiles, name, group, matchIP)
		}
		if len(candidates) == 0 {
			if group != "" {
				return fmt.Errorf("Profile %q not found in group %q", name, group)
			}
			return fmt.Errorf("Profile %q not found", name)
		}
		if command == "connect" {
			return connect(connectionTarget(candidates, group), remoteCommand, tty)
		}
		item = candidates[0]
		if name == "" || len(candidates) > 1 {
			action := command
			if action == "" {
				action = "connect"
			}
			index, err := selectProfile(reader, candidates, action)
			if err != nil || index < 0 {
				return err
			}
			item = candidates[index]
			if command == "" {
				return connect(item, "", false)
			}
			if command == "delete" {
				answer, err := prompt(reader, fmt.Sprintf("Delete profile %q? [y/N]", item.Name))
				if err != nil || !strings.EqualFold(answer, "y") {
					return err
				}
			}
		}
	}
	original := item
	if command == "edit" {
		if err := store.decrypt(&item); err != nil {
			return err
		}
	}
	if command != "delete" {
		item, err = readProfile(reader, item)
		if err != nil {
			return err
		}
	}
	return store.update(command, original, item)
}

func connectionTarget(candidates []profile, group string) profile {
	for _, item := range candidates {
		if item.groupName() == group {
			return item
		}
	}
	return candidates[0]
}

func findTargetProfiles(profiles []profile, name, group string, matchIP bool) []profile {
	host := strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
	var names, hosts []profile
	for _, item := range profiles {
		if !item.matchesGroup(group) {
			continue
		}
		if item.Name == name {
			names = append(names, item)
		} else if matchIP && item.Host == host {
			hosts = append(hosts, item)
		}
	}
	if len(names) > 0 {
		return names
	}
	return hosts
}

func findInGroup(profiles []profile, name, group string) int {
	return slices.IndexFunc(profiles, func(item profile) bool {
		return item.Name == name && (group == "" || item.groupName() == group)
	})
}

func prompt(reader *bufio.Reader, label string) (string, error) {
	fmt.Fprint(os.Stderr, label+": ")
	value, err := readLine(reader)
	return strings.TrimSpace(value), err
}

func readLine(reader *bufio.Reader) (string, error) {
	value, err := reader.ReadString('\n')
	if errors.Is(err, io.EOF) && len(value) > 0 {
		err = nil
	}
	return strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r"), err
}

func field(reader *bufio.Reader, label, current string) (string, error) {
	if current != "" {
		label += " [" + current + "]"
	}
	value, err := prompt(reader, label)
	if value == "" {
		value = current
	}
	return value, err
}

func readProfile(reader *bufio.Reader, item profile) (profile, error) {
	var err error
	item.Host, err = field(reader, "Host", item.Host)
	if err != nil {
		return item, err
	}
	item.Host = strings.TrimSuffix(strings.TrimPrefix(item.Host, "["), "]")
	if !validHost.MatchString(item.Host) || strings.HasPrefix(item.Host, "-") {
		return item, errors.New("Enter a valid hostname or IP address")
	}
	port, err := field(reader, "Port", strconv.Itoa(item.Port))
	if err != nil {
		return item, err
	}
	item.Port, err = strconv.Atoi(port)
	if err != nil || item.Port < 1 || item.Port > 65535 {
		return item, errors.New("Port must be between 1 and 65535")
	}
	item.User, err = field(reader, "Username", item.User)
	if err != nil {
		return item, err
	}
	if item.User == "" || strings.ContainsAny(item.User, " \t\r\n\x00") {
		return item, errors.New("Enter a valid SSH username")
	}
	item.Group, err = field(reader, "Group", item.groupName())
	if err != nil {
		return item, err
	}
	if strings.ContainsAny(item.Group, "\r\n\t\x00\x1b") {
		return item, errors.New("Enter a valid group name")
	}
	method := "password"
	if item.PrivateKey != "" {
		method = "key"
	}
	method, err = field(reader, "Authentication (password/key)", method)
	if err != nil {
		return item, err
	}
	switch strings.ToLower(method) {
	case "key":
		path, err := field(reader, "Private key path", item.PrivateKey)
		if err != nil {
			return item, err
		}
		item.PrivateKey, err = privateKeyPath(path)
		if err != nil {
			return item, err
		}
		item.Password = ""
		return item, nil
	case "password":
		item.PrivateKey = ""
	default:
		return item, errors.New("Choose password or key authentication")
	}
	password, err := readPassword(reader, item.Password != "")
	if err != nil {
		return item, err
	}
	if password != "" {
		item.Password = password
	}
	if item.Password == "" || strings.ContainsRune(item.Password, 0) {
		return item, errors.New("Enter a valid password")
	}
	return item, nil
}

func privateKeyPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("Enter a private key path")
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	return filepath.Abs(path)
}

func readPassword(reader *bufio.Reader, keep bool) (string, error) {
	info, err := os.Stdin.Stat()
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		state, interactive := terminalState()
		if !interactive {
			return "", errors.New("Unable to read terminal settings for hidden password input")
		}
		restore, err := setTerminalMode(state, nil, "-echo")
		if err != nil {
			return "", err
		}
		defer restore()
		defer fmt.Fprintln(os.Stderr)
	}
	label := "Password"
	if keep {
		label += " (press Enter to keep current password)"
	}
	fmt.Fprint(os.Stderr, label+": ")
	return readLine(reader)
}

func connect(item profile, remoteCommand string, tty bool) error {
	args := []string{"-F", "/dev/null", "-o", "StrictHostKeyChecking=accept-new"}
	var env []string
	if item.PrivateKey != "" {
		args = append(args, "-o", "PreferredAuthentications=publickey",
			"-o", "IdentitiesOnly=yes", "-i", item.PrivateKey)
	} else {
		executable, err := os.Executable()
		if err != nil {
			return err
		}
		args = append(args, "-o", "PreferredAuthentications=password", "-o", "NumberOfPasswordPrompts=1")
		env = append(os.Environ(),
			"SSH_ASKPASS="+executable, "SSH_ASKPASS_REQUIRE=force",
			askpassProfile+"="+item.Name, askpassGroup+"="+item.groupName(), askpassEndpoint+"="+item.endpoint())
	}
	if tty {
		args = append(args, "-t")
	}
	args = append(args, "-p", strconv.Itoa(item.Port), "-l", item.User, "--", item.Host)
	if remoteCommand != "" {
		args = append(args, remoteCommand)
	}
	cmd := exec.Command("ssh", args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("SSH connection ended: %w", err)
	}
	return nil
}
