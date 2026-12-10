package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

const keySize = 32

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".sshpass", "profiles.json"), nil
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

func load(path string) ([]profile, error) {
	profiles, err := readProfiles(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var aead cipher.AEAD
	for i, item := range profiles {
		if item.PrivateKey != "" && item.Password == "" {
			continue
		}
		if aead == nil {
			aead, err = configCipher(path, false)
			if err != nil {
				return nil, err
			}
		}
		encrypted, err := base64.StdEncoding.DecodeString(item.Password)
		if err != nil || len(encrypted) < aead.NonceSize()+aead.Overhead() {
			return nil, fmt.Errorf("Invalid encrypted password format for profile %q", item.Name)
		}
		nonce := encrypted[:aead.NonceSize()]
		password, err := aead.Open(nil, nonce, encrypted[aead.NonceSize():], passwordContext(item))
		if err != nil {
			return nil, fmt.Errorf("Decrypt password for profile %q: %w", item.Name, err)
		}
		profiles[i].Password = string(password)
	}
	return profiles, nil
}

func passwordContext(item profile) []byte {
	return []byte(item.Name + "\n" + item.endpoint())
}

// Call save and configCipher with create=true only while holding the config lock.
func save(path string, profiles []profile) error {
	var aead cipher.AEAD
	encrypted := slices.Clone(profiles)
	for i, item := range encrypted {
		if item.PrivateKey != "" && item.Password == "" {
			continue
		}
		if aead == nil {
			var err error
			aead, err = configCipher(path, true)
			if err != nil {
				return err
			}
		}
		nonce := make([]byte, aead.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		sealed := aead.Seal(nonce, nonce, []byte(item.Password), passwordContext(item))
		encrypted[i].Password = base64.StdEncoding.EncodeToString(sealed)
	}
	data, err := json.MarshalIndent(encrypted, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(path, append(data, '\n'))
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

func lockConfig(path string) (func(), error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "profiles.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, err
	}
	return func() { lock.Close() }, nil
}

func migrate(path, legacyDir string) error {
	legacyPath := filepath.Join(legacyDir, "sshpass", "profiles.json")
	if _, err := os.Stat(legacyPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	unlock, err := lockConfig(path)
	if err != nil {
		return err
	}
	defer unlock()
	legacy, err := readProfiles(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := save(path, legacy); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	current, err := load(path)
	if err != nil {
		return err
	}
	if !slices.Equal(current, legacy) {
		return fmt.Errorf("Profile files differ. Check %s and %s before retrying.", path, legacyPath)
	}
	return os.Remove(legacyPath)
}
