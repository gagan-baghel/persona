package profile

import (
	"errors"
	"os"
	"strings"

	agy "github.com/nwverse/persona/server/internal/agentexec/agy"
)

// This file owns the file-storage sign-in import for a managed Antigravity
// profile. It uses the same registry, lock and home layout as the login and
// remove flows, so an import serializes with a login and reads the same
// registered-profile list.

// ImportToken copies the agy file-storage token at source into profile id's
// private sign-in. replace allows overwriting a sign-in the profile already
// has; a profile on agy's newer unified sign-in is never overwritten. It
// returns the imported sign-in's identity digest, never its contents.
func ImportToken(home, id, source string, replace bool) (string, error) {
	if !validAgyProfileID(id) {
		return "", errors.New("agy-profile: invalid profile ID")
	}
	contents, err := ReadPrivateFile(source)
	if err != nil {
		return "", err
	}
	identity, valid := agy.ParseToken(string(contents))
	if !valid || !strings.HasPrefix(strings.TrimSpace(string(contents)), "{") {
		return "", errors.New("agy-profile: the file is not an Antigravity sign-in token")
	}
	root, err := openAgyProfileRegistry(home, false)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	lock, err := lockAgyProfiles(root, id+".login.lock")
	if err != nil {
		return "", err
	}
	defer lock.Close()
	profiles, err := readAgyProfiles(root)
	if err != nil {
		return "", err
	}
	registered := false
	for _, p := range profiles {
		registered = registered || p.ID == id
	}
	if !registered {
		return "", ErrNotFound
	}
	if err := prepareAgyProfileHome(root, home, id, false); err != nil {
		return "", err
	}
	virtual, err := openAgyVirtualHome(root, id, false)
	if err != nil {
		return "", err
	}
	defer virtual.Close()
	data, err := openAgyProfileData(virtual, false)
	if err != nil {
		return "", err
	}
	defer data.Close()
	for _, name := range []string{agy.UnifiedSessionFile, agy.UnifiedTokenFile} {
		if _, err := data.Lstat(name); err == nil {
			return "", errors.New("agy-profile: this profile uses Antigravity's newer sign-in; sign it in with agy-profile login")
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if info, err := data.Lstat(agy.LegacyTokenFile); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("agy-profile: the profile's sign-in is not a regular file")
		}
		if !replace {
			return "", errors.New("agy-profile: the profile is already signed in; pass --replace to overwrite it")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := ReplaceFile(data, agy.LegacyTokenFile, contents); err != nil {
		return "", err
	}
	return identity, nil
}
