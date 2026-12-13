package access

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	harnessPrefix = Prefix + "harness-"
	harnessTTL    = 5 * time.Minute
)

// HarnessSecret recognizes the local-only credential even after revocation.
func HarnessSecret(secret string) bool { return strings.HasPrefix(secret, harnessPrefix) }

// HarnessKey creates a provisional credential with its exact catalog scope in the same write.
func HarnessKey(name string, models []string) (Issued, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 120 {
		return Issued{}, errors.New("Use a name between 1 and 120 characters")
	}
	if len(models) == 0 || len(models) > 500 {
		return Issued{}, errors.New("Select between 1 and 500 desktop connection models")
	}
	seen := make(map[string]bool, len(models))
	for _, ref := range models {
		provider, model, ok := strings.Cut(ref, "/")
		if !ok || provider == "" || model == "" || strings.HasSuffix(model, "/") || len(ref) > 300 ||
			strings.ContainsRune(ref, '*') || strings.ContainsFunc(ref, unicode.IsControl) ||
			ref != strings.TrimSpace(ref) || !utf8.ValidString(ref) || seen[ref] {
			return Issued{}, errors.New("Select distinct model IDs from the Magpie catalog")
		}
		seen[ref] = true
	}
	id, err := random(12)
	if err != nil {
		return Issued{}, err
	}
	token, err := random(24)
	if err != nil {
		return Issued{}, err
	}
	mu.Lock()
	defer mu.Unlock()
	keys, err := load()
	if err != nil {
		return Issued{}, err
	}
	now := Now().Round(0)
	keys, _ = prune(keys, now)
	key := Key{ID: id, Name: name, Secret: harnessPrefix + token, Models: slices.Clone(models), Expires: now.Add(harnessTTL)}
	if err := save(append(keys, key)); err != nil {
		return Issued{}, err
	}
	return harnessIssued(key), nil
}

// ReadHarnessKey returns an enabled credential to the local pairing helper.
func ReadHarnessKey(id string) (Issued, error) {
	mu.Lock()
	defer mu.Unlock()
	keys, err := load()
	if err != nil {
		return Issued{}, err
	}
	i := harnessIndex(keys, id)
	if i < 0 || keys[i].Off || keys[i].expired(Now()) {
		return Issued{}, errUnknown
	}
	return harnessIssued(keys[i]), nil
}

// CommitHarnessKey durably activates id and retires the previous credential together.
func CommitHarnessKey(id, previousID string) error {
	mu.Lock()
	defer mu.Unlock()
	keys, err := load()
	if err != nil {
		return err
	}
	i := harnessIndex(keys, id)
	if i < 0 || keys[i].Off || keys[i].expired(Now()) {
		return errUnknown
	}
	previous := harnessIndex(keys, previousID)
	if keys[i].Expires.IsZero() && (previous < 0 || previous == i) {
		return nil
	}
	keys[i].Expires = time.Time{}
	if previous >= 0 && previous != i {
		keys = slices.Delete(keys, previous, previous+1)
	}
	return save(keys)
}

// RevokeHarnessKey removes a desktop connection credential, if still present.
func RevokeHarnessKey(id string) error {
	mu.Lock()
	defer mu.Unlock()
	keys, err := load()
	if err != nil {
		return err
	}
	i := harnessIndex(keys, id)
	if i < 0 {
		return nil
	}
	return save(slices.Delete(keys, i, i+1))
}

func harnessIndex(keys []Key, id string) int {
	return slices.IndexFunc(keys, func(k Key) bool { return k.ID == id && HarnessSecret(k.Secret) })
}

func harnessIssued(k Key) Issued {
	return Issued{ID: k.ID, Name: k.Name, Key: k.Secret, Models: k.Models, Expires: k.Expires}
}
