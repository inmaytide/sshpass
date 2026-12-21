package main

import (
	"bufio"
	"os"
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
	path := filepath.Join(t.TempDir(), "sshpass", "profiles.json")
	initial := profile{Name: "测试", Port: 22}
	item, err := readProfile(bufio.NewReader(strings.NewReader("localhost\n\nroot\n\n\n example \n")), initial)
	if err != nil {
		t.Fatal(err)
	}
	if item.Port != 22 || item.User != "root" || item.Group != "default" || item.Password != " example " {
		t.Fatal("Default port, full username, or password whitespace was not preserved")
	}
	if err := update(path, "add", initial, item); err != nil {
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
	if err := update(path, "edit", item, edited); err != nil {
		t.Fatal(err)
	}
	profiles, err := load(path)
	if err != nil || len(profiles) != 1 || profiles[0] != edited || edited.Port != 2222 || edited.User != "root" || edited.Group != "production" || edited.Password != item.Password {
		t.Fatalf("读取修改后的配置失败，读取错误：%v", err)
	}
	if err := update(path, "delete", item, item); err == nil {
		t.Fatal("过期的配置不应覆盖较新的修改")
	}
	if err := update(path, "delete", edited, edited); err != nil {
		t.Fatal(err)
	}
	profiles, err = load(path)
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
	if err := connect(item); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateEncryptsLegacyPassword(t *testing.T) {
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, "sshpass", "profiles.json")
	path := filepath.Join(t.TempDir(), ".sshpass", "profiles.json")
	if err := os.Mkdir(filepath.Dir(legacyPath), 0700); err != nil {
		t.Fatal(err)
	}
	const password = "legacy test password"
	legacy := `[{"name":"test","host":"localhost","port":22,"user":"admin","password":"` + password + `"}]`
	if err := os.WriteFile(legacyPath, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	if err := migrate(path, legacyDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("旧文件应已移除，得到 %v", err)
	}
	profiles, err := load(path)
	if err != nil || len(profiles) != 1 || profiles[0].Password != password || profiles[0].groupName() != "default" {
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
	tampered := strings.Replace(string(data), "localhost", "different-host", 1)
	if err := os.WriteFile(path, []byte(tampered), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(path); err == nil {
		t.Fatal("配置地址遭到修改后应无法解密")
	}
}

func TestPrivateKeyProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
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
	if err := update(path, "add", profile{}, item); err != nil {
		t.Fatal(err)
	}
	profiles, err := load(path)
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
	if err := connect(item); err != nil {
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
