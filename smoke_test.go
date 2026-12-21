package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileLifecycle(t *testing.T) {
	stdin := os.Stdin
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer writer.Close()
	os.Stdin = input
	defer func() { os.Stdin = stdin }()
	path := filepath.Join(t.TempDir(), "sshpass", "profiles.db")
	isolateConfig(t)
	store := testStore(t, path)
	initial := profile{Name: "测试", Port: 22}
	item, err := readProfile(bufio.NewReader(strings.NewReader("localhost\n\nroot\n\n\n example \n")), initial)
	if err != nil {
		t.Fatal(err)
	}
	if item.Port != 22 || item.User != "root" || item.Group != "default" || item.Password != " example " {
		t.Fatal("Default port, full username, or password whitespace was not preserved")
	}
	if err := store.update("add", initial, item); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("配置权限为 %o", info.Mode().Perm())
	}
	edited, err := readProfile(bufio.NewReader(strings.NewReader("\n2222\n\nproduction\n\n\n")), item)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.search(item.Name, false)
	if err != nil || len(before) != 1 {
		t.Fatalf("search: %v", err)
	}
	if err := store.update("edit", before[0], edited); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.search("", false)
	if err != nil || len(profiles) != 1 || store.decrypt(&profiles[0]) != nil || profiles[0] != edited || edited.Port != 2222 || edited.User != "root" || edited.Group != "production" || edited.Password != item.Password {
		t.Fatalf("读取修改后的配置失败，读取错误：%v", err)
	}
	if err := store.update("delete", before[0], item); err == nil {
		t.Fatal("过期的配置不应覆盖较新的修改")
	}
	current, err := store.search(edited.Name, false)
	if err != nil || len(current) != 1 {
		t.Fatalf("search: %v", err)
	}
	if err := store.update("delete", current[0], edited); err != nil {
		t.Fatal(err)
	}
	profiles, err = store.search("", false)
	if err != nil || len(profiles) != 0 {
		t.Fatalf("删除后应无配置，读取错误：%v", err)
	}
}

func TestConnectInvokesSSH(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ssh")
	script := `#!/bin/sh
set -eu
[ "$*" = "-F /dev/null -o StrictHostKeyChecking=accept-new -o PreferredAuthentications=password -o NumberOfPasswordPrompts=1 -p 2222 -l admin -- localhost" ]
[ -x "$SSH_ASKPASS" ]
[ "$SSH_ASKPASS_REQUIRE" = "force" ]
[ "$SSHPASS_INTERNAL_PROFILE" = "test" ]
[ "$SSHPASS_INTERNAL_ENDPOINT" = "admin@localhost:2222" ]
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	item := profile{Name: "test", Host: "localhost", Port: 2222, User: "admin"}
	if err := connect(item, "", false); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateEncryptsLegacyPassword(t *testing.T) {
	isolateConfig(t)
	legacyDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(legacyDir, "sshpass", "profiles.json")
	path := filepath.Join(t.TempDir(), ".sshpass", "profiles.db")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0700); err != nil {
		t.Fatal(err)
	}
	const password = "legacy test password"
	legacy := `[{"name":"test","host":"localhost","port":22,"user":"admin","password":"` + password + `"}]`
	if err := os.WriteFile(legacyPath, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	store := testStore(t, path)
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("旧文件应已移除，得到 %v", err)
	}
	profiles, err := store.search("", false)
	if err != nil || len(profiles) != 1 || store.decrypt(&profiles[0]) != nil || profiles[0].Password != password || profiles[0].groupName() != "default" {
		t.Fatalf("迁移后应能解密原密码，读取错误：%v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), password) {
		t.Fatal("配置含明文密码")
	}
	keyPath := filepath.Join(filepath.Dir(path), "key")
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("密钥权限为 %o", info.Mode().Perm())
	}
	if _, err := store.Exec("UPDATE profiles SET host='different-host' WHERE name='test'"); err != nil {
		t.Fatal(err)
	}
	profiles, err = store.search("test", false)
	if err != nil || len(profiles) != 1 {
		t.Fatal(err)
	}
	if store.decrypt(&profiles[0]) == nil {
		t.Fatal("配置地址遭到修改后应无法解密")
	}
}

func TestPrivateKeyProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.db")
	isolateConfig(t)
	store := testStore(t, path)
	keyPath := filepath.Join(dir, "my SSH key")
	existing := profile{Name: "server", Host: "localhost", Port: 22, User: "root", Password: "old password"}
	input := bufio.NewReader(strings.NewReader("\n\n\n\nkey\n" + keyPath + "\n"))
	item, err := readProfile(input, existing)
	if err != nil {
		t.Fatal(err)
	}
	if item.PrivateKey != keyPath || item.Password != "" {
		t.Fatal("Switching to key authentication must retain the path and clear the password")
	}
	if err := store.update("add", profile{}, item); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.search("", false)
	if err != nil || len(profiles) != 1 || profiles[0] != item {
		t.Fatalf("Unable to read key profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "key")); !os.IsNotExist(err) {
		t.Fatalf("A key-only configuration should not generate a password encryption key: %v", err)
	}

	script := `#!/bin/sh
set -eu
[ "$5" = "-o" ]
[ "$6" = "PreferredAuthentications=publickey" ]
[ "$8" = "IdentitiesOnly=yes" ]
[ "$9" = "-i" ]
[ "${10}" = "$EXPECTED_PRIVATE_KEY" ]
[ -z "${SSHPASS_INTERNAL_PROFILE:-}" ]
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("EXPECTED_PRIVATE_KEY", keyPath)
	t.Setenv(askpassProfile, "")
	if err := connect(item, "", false); err != nil {
		t.Fatal(err)
	}
}

func TestGroupFilter(t *testing.T) {
	profiles := []profile{
		{Name: "db", Group: "cn-Production", Host: "192.0.2.1"},
		{Name: "db", Group: "prod"},
		{Name: "db"},
	}
	got := findTargetProfiles(profiles, "db", "prod", true)
	if len(got) != 2 || connectionTarget(got, "prod") != profiles[1] || connectionTarget(got, "PRO") != profiles[0] {
		t.Fatalf("unexpected group selection: %v", got)
	}
	got = findTargetProfiles(profiles, "192.0.2.1", "N-PRO", true)
	if len(got) != 1 || got[0] != profiles[0] {
		t.Fatalf("unexpected host selection: %v", got)
	}
	if !profiles[2].matchesGroup("FAU") || !profiles[0].matchesGroup("") || findInGroup(profiles, "db", "PRO") != -1 {
		t.Fatal("unexpected default, empty or exact group matching")
	}
}

func isolateConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func testStore(t *testing.T, path string) *profileStore {
	t.Helper()
	s, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestEncryptedImportAndConcurrentEdit(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.db")
	old := filepath.Join(dir, "profiles.json")
	aead, err := configCipher(path, true)
	if err != nil {
		t.Fatal(err)
	}
	p := profile{Name: "db", Host: "localhost", Port: 22, User: "admin"}
	nonce := make([]byte, aead.NonceSize())
	p.Password = base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte("old password"), passwordContext(p)))
	writeJSON := func(items []profile) {
		data, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(old, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON([]profile{p, p})
	if s, err := openStore(path); err == nil {
		s.Close()
		t.Fatal("duplicate import should roll back")
	}
	writeJSON([]profile{p})
	s := testStore(t, path)
	other := testStore(t, path)
	get := func(name string) profile {
		rows, err := s.search(name, false)
		if err != nil || len(rows) != 1 {
			t.Fatalf("search %s: %v", name, err)
		}
		return rows[0]
	}
	before := get("db")
	edited := before
	if err := s.decrypt(&edited); err != nil || edited.Password != "old password" {
		t.Fatalf("decrypt: %v", err)
	}
	second := edited
	second.Name = "web"
	if err := other.update("add", profile{}, second); err != nil {
		t.Fatal(err)
	}
	unchanged := get("web")
	edited.Port = 2222
	if err := s.update("edit", before, edited); err != nil {
		t.Fatal(err)
	}
	if err := other.update("delete", before, before); err == nil {
		t.Fatal("accepted stale snapshot")
	}
	if get("web") != unchanged {
		t.Fatal("unrelated row changed")
	}
	if err := other.update("delete", get("db"), profile{}); err != nil {
		t.Fatal(err)
	}
	reopened := testStore(t, path)
	if rows, err := reopened.search("db", false); err != nil || len(rows) != 0 {
		t.Fatal("import repeated")
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "key")); err != nil {
		t.Fatal(err)
	}
	if err := s.update("add", profile{}, edited); err == nil {
		t.Fatal("replaced missing key")
	}
}

func TestConcurrentFirstWrites(t *testing.T) {
	isolateConfig(t)
	path := filepath.Join(t.TempDir(), "profiles.db")
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, group := range []string{"dev", "prod"} {
		go func() {
			<-start
			s, err := openStore(path)
			if err == nil {
				err = s.update("add", profile{}, profile{Name: "db", Group: group, Host: "::1", Port: 22, User: "admin", Password: group})
				s.Close()
			}
			done <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	s := testStore(t, path)
	items, err := s.search("[::1]", true)
	if err != nil || len(items) != 2 {
		t.Fatalf("expected two rows: %v", err)
	}
	for _, item := range items {
		if err := s.decrypt(&item); err != nil || item.Password != item.Group {
			t.Fatalf("decrypt: %v", err)
		}
	}
}

func TestConnectWithoutTarget(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{{"-c"}, {"-c", "-g", "dev"}} {
		if err := run(args); err != nil {
			t.Fatalf("sshpass %v: %v", args, err)
		}
	}
}

func TestRemoteCommand(t *testing.T) {
	isolateConfig(t)
	path, err := configPath()
	if err != nil {
		t.Fatal(err)
	}
	s := testStore(t, path)
	item := profile{Name: "db", Group: "prod", Host: "192.0.2.1", Port: 22, User: "admin", PrivateKey: "/tmp/key"}
	if err := s.update("add", profile{}, item); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("LOG", filepath.Join(dir, "args"))
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$LOG\"\nexit 37\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const command = `echo "$HOME" && id -g`
	for _, tc := range []struct {
		args []string
		tty  bool
	}{
		{[]string{"-c", "db", command}, false},
		{[]string{"-g", "prod", "-c", item.Host, "-t", command}, true},
	} {
		err := run(tc.args)
		var status *exec.ExitError
		if !errors.As(err, &status) || status.ExitCode() != 37 {
			t.Fatalf("exit: %v", err)
		}
		data, err := os.ReadFile(os.Getenv("LOG"))
		if err != nil || !strings.HasSuffix(string(data), "--\n"+item.Host+"\n"+command+"\n") || strings.Contains(string(data), "\n-t\n") != tc.tty {
			t.Fatalf("ssh args: %q, %v", data, err)
		}
	}
	for _, args := range [][]string{{"-c", "db", " "}, {"-c", "db", "-t"}, {"-c", "db", "df", "-h"}, {"-e", "db", "id"}} {
		if err := run(args); err == nil || !strings.HasPrefix(err.Error(), "Usage:") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
