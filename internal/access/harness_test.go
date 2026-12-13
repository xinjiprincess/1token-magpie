package access

import (
	"slices"
	"testing"
	"time"
)

func TestHarnessKeyLifecycle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	advance := clockAt(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	models := []string{"plan/m1", "group/both", "relay/provider/model"}
	for _, invalid := range [][]string{nil, {"plan"}, {"plan/*"}, {"plan/m1", "plan/m1"}, {"group/"}} {
		if _, err := HarnessKey("Xbot", invalid); err == nil {
			t.Errorf("provisioned invalid scope %v", invalid)
		}
	}
	old, err := HarnessKey("Xbot", models)
	if err != nil || !HarnessSecret(old.Key) || !old.Expires.Equal(Now().Add(5*time.Minute)) {
		t.Fatal("provisioning did not produce a five-minute credential", err)
	}
	if who, ok := Authenticate(old.Key); !ok || !who.Harness || !slices.Equal(who.Models, models) || who.Allows("m1", "PLAN/m1", "group/other") {
		t.Fatal("provisioning did not bind the exact scope", who, ok)
	}
	if err := CommitHarnessKey(old.ID, ""); err != nil {
		t.Fatal(err)
	}
	current, err := HarnessKey("Xbot", []string{"plan/m1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate(old.Key); !ok {
		t.Fatal("provisioning disabled the existing connection")
	}
	for range 2 {
		if err := CommitHarnessKey(current.ID, old.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := Authenticate(old.Key); ok {
		t.Fatal("committing the replacement left the old credential enabled")
	}
	advance(5 * time.Minute)
	read, err := ReadHarnessKey(current.ID)
	if err != nil || !read.Expires.IsZero() || read.Key != current.Key {
		t.Fatal("an active credential was expired or changed", err)
	}
	unclaimed, err := HarnessKey("Xfriend", models)
	if err != nil {
		t.Fatal(err)
	}
	advance(5 * time.Minute)
	if err := CommitHarnessKey(unclaimed.ID, ""); err == nil {
		t.Fatal("committed an expired provisional credential")
	}
	if _, ok := Authenticate(unclaimed.Key); ok {
		t.Fatal("expired provisional credential still authenticates")
	}
	if _, err := Update("models-key", Change{Key: current.ID}); err == nil {
		t.Fatal("generic caller-key management changed the connection scope")
	}
	if _, err := Update("copy-key", Change{Key: current.ID}); err == nil {
		t.Fatal("generic caller-key management returned the connection key")
	}
	if err := RevokeHarnessKey(current.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate(current.Key); ok {
		t.Fatal("revoked credential still authenticates")
	}
}

func TestHarnessKeysStayOutOfBackup(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	id, secret := addKey(t, "Regular")
	local, err := HarnessKey("Local Xbot", []string{"plan/m1"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := Export()
	if err != nil || len(keys) != 1 || keys[0].ID != id || keys[0].Secret != secret {
		t.Fatal("backup did not exclusively export the regular key", err)
	}
	remote := Key{ID: "elsewhere", Secret: harnessPrefix + "elsewhere", Models: []string{"plan/m1"}}
	if err := Restore(append(keys, remote)); err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate(remote.Secret); ok {
		t.Fatal("restore accepted a credential issued on another desktop")
	}
	if _, ok := Authenticate(local.Key); !ok {
		t.Fatal("restore removed this desktop's credential")
	}
}
