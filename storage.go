package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "modernc.org/sqlite"
)

const keySize = 32

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sshpass", "profiles.db"), nil
}

func readPrivate(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("Expected a private regular file: %s", path)
	}
	return io.ReadAll(file)
}

func readProfiles(path string) ([]profile, error) {
	data, err := readPrivate(path)
	if err != nil {
		return nil, err
	}
	var profiles []profile
	if err := json.Unmarshal(data, &profiles); err != nil {
		return nil, errors.New("Unable to parse the SSH profiles file")
	}
	return profiles, nil
}

func passwordContext(item profile) []byte {
	return []byte(item.Name + "\n" + item.endpoint())
}

func configCipher(path string, create bool) (cipher.AEAD, error) {
	keyPath := filepath.Join(filepath.Dir(path), "key")
	key, err := readPrivate(keyPath)
	if create && errors.Is(err, os.ErrNotExist) {
		key = make([]byte, keySize)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		err = writePrivate(keyPath, key)
	}
	if err != nil {
		return nil, fmt.Errorf("Read or create the encryption key: %w", err)
	}
	if len(key) != keySize {
		return nil, errors.New("Invalid SSH password encryption key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func writePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".sshpass-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

type profileStore struct {
	*sql.DB
	path string
}

func openStore(path string) (*profileStore, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	f.Close()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("Expected a private regular file: %s", path)
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &profileStore{db, path}
	var version int
	err = db.QueryRow("PRAGMA user_version").Scan(&version)
	if err == nil && version == 0 {
		err = s.initialize()
	}
	if err == nil && version > 1 {
		err = fmt.Errorf("Unsupported profiles schema version %d", version)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// The schema and initial import commit together. A second process may have
// completed the import while we waited for the immediate transaction.
func (s *profileStore) initialize() error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 1 {
		return nil
	}
	if version != 0 {
		return fmt.Errorf("Unsupported profiles schema version %d", version)
	}
	_, err = tx.Exec(`CREATE TABLE profiles (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL, group_name TEXT NOT NULL,
		host TEXT NOT NULL, port INTEGER NOT NULL, username TEXT NOT NULL,
		password TEXT NOT NULL, private_key TEXT NOT NULL,
		UNIQUE (name, group_name)
	);
	CREATE INDEX profiles_host ON profiles(host);
	PRAGMA user_version=1;`)
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(s.path), "profiles.json")
	items, err := readProfiles(path)
	hasJSON := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for i := range items {
		if err := s.decrypt(&items[i]); err != nil {
			return err
		}
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	legacyPath := filepath.Join(dir, "sshpass", "profiles.json")
	legacy, err := readProfiles(legacyPath)
	hasLegacy := err == nil && legacyPath != path
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if hasLegacy {
		if hasJSON && !slices.Equal(items, legacy) {
			return fmt.Errorf("Profile files differ. Check %s and %s before retrying.", path, legacyPath)
		}
		items = legacy
	}
	for _, item := range items {
		if err := s.insert(tx, item); err != nil {
			return fmt.Errorf("Import profile %q: %w", item.Name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if hasLegacy {
		if err := os.Remove(legacyPath); err != nil {
			return fmt.Errorf("Imported profiles but could not remove plaintext file: %w", err)
		}
	}
	return nil
}

func (s *profileStore) decrypt(item *profile) error {
	if item.PrivateKey != "" && item.Password == "" {
		return nil
	}
	aead, err := configCipher(s.path, false)
	if err != nil {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(item.Password)
	if err != nil || len(data) < aead.NonceSize()+aead.Overhead() {
		return fmt.Errorf("Invalid encrypted password format for profile %q", item.Name)
	}
	n := aead.NonceSize()
	password, err := aead.Open(nil, data[:n], data[n:], passwordContext(*item))
	if err != nil {
		return fmt.Errorf("Decrypt password for profile %q: %w", item.Name, err)
	}
	item.Password = string(password)
	return nil
}

func (s *profileStore) encrypt(tx *sql.Tx, item *profile) error {
	if item.PrivateKey != "" && item.Password == "" {
		return nil
	}
	aead, err := configCipher(s.path, false)
	if errors.Is(err, os.ErrNotExist) {
		var used bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM profiles WHERE password <> '')").Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("Missing encryption key. Restore the original key before saving passwords.")
		}
		aead, err = configCipher(s.path, true)
	}
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	item.Password = base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(item.Password), passwordContext(*item)))
	return nil
}

// Search returns encrypted passwords. Only edit and SSH_ASKPASS need plaintext.
func (s *profileStore) search(name string, matchIP bool) ([]profile, error) {
	query := "SELECT name,group_name,host,port,username,password,private_key FROM profiles"
	var args []any
	if name != "" {
		query += " WHERE name=?"
		args = append(args, name)
		if matchIP {
			query += " OR host=?"
			args = append(args, strings.TrimSuffix(strings.TrimPrefix(name, "["), "]"))
		}
	}
	rows, err := s.Query(query+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []profile
	for rows.Next() {
		var p profile
		if err := rows.Scan(&p.Name, &p.Group, &p.Host, &p.Port, &p.User, &p.Password, &p.PrivateKey); err != nil {
			return nil, err
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (s *profileStore) insert(tx *sql.Tx, p profile) error {
	if err := s.encrypt(tx, &p); err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO profiles(name,group_name,host,port,username,password,private_key)
	VALUES(?,?,?,?,?,?,?) ON CONFLICT(name,group_name) DO NOTHING`, p.Name, p.groupName(), p.Host, p.Port, p.User, p.Password, p.PrivateKey)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return fmt.Errorf("Profile %q already exists in group %q", p.Name, p.groupName())
	}
	return err
}

// Compare the encrypted snapshot selected before prompting to reject stale edits.
func (s *profileStore) update(command string, original, item profile) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if command == "add" {
		if err := s.insert(tx, item); err != nil {
			return err
		}
		return tx.Commit()
	}
	query := "DELETE FROM profiles"
	var args []any
	if command == "edit" {
		if err := s.encrypt(tx, &item); err != nil {
			return err
		}
		query = "UPDATE profiles SET name=?,group_name=?,host=?,port=?,username=?,password=?,private_key=?"
		args = []any{item.Name, item.groupName(), item.Host, item.Port, item.User, item.Password, item.PrivateKey}
	} else if command != "delete" {
		return errors.New("Invalid profile operation")
	}
	query += " WHERE name=? AND group_name=? AND host=? AND port=? AND username=? AND password=? AND private_key=?"
	args = append(args, original.Name, original.groupName(), original.Host, original.Port, original.User, original.Password, original.PrivateKey)
	res, err := tx.Exec(query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("The profile changed in another process. Try again.")
	}
	return tx.Commit()
}
