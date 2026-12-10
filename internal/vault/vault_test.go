package vault

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func master64(b byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, keySize))
}

func open(t *testing.T, spec string) *Vault {
	t.Helper()
	v, err := New(spec)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNewRefusesABadKeyWithoutSayingIt(t *testing.T) {
	for _, spec := range []string{"", "hunter2", master64(1)[:20], master64(0), master64(1) + ",", master64(1) + ",nope"} {
		_, err := New(spec)
		if err == nil {
			t.Errorf("%q was taken as a key", spec)
		} else if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "nope") {
			t.Errorf("the error shows the key: %v", err)
		}
	}
}

func TestSealOpensOnlyWhereItWasSealed(t *testing.T) {
	v := open(t, master64(1))
	k, wrapped, err := v.NewKey([]byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("likes long walks on the cliff")
	sealed := k.Seal("body", plain)
	if bytes.Contains(sealed, plain) || bytes.Equal(sealed, k.Seal("body", plain)) {
		t.Fatal("sealed shows its text, or seals the same twice")
	}
	again, stale, err := v.Unwrap([]byte("a"), wrapped)
	if err != nil || stale {
		t.Fatalf("unwrap: stale %v, %v", stale, err)
	}
	if got, err := again.Open("body", sealed); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("open: %q, %v", got, err)
	}
	other, _, _ := v.NewKey([]byte("b"))
	if _, err := other.Open("body", sealed); !errors.Is(err, ErrSealed) {
		t.Error("another record's key opened it")
	}
	if _, err := k.Open("photo", sealed); !errors.Is(err, ErrSealed) {
		t.Error("it opened in another slot")
	}
	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 1
		if _, err := k.Open("body", bad); !errors.Is(err, ErrSealed) {
			t.Fatalf("byte %d changed and it still opened", i)
		}
	}
	for name, w := range map[string][]byte{"short": wrapped[:2], "cut": wrapped[:10], "another master": open(t, master64(2)).Wrap(k)} {
		if _, _, err := v.Unwrap([]byte("a"), w); !errors.Is(err, ErrSealed) {
			t.Errorf("%s: unwrapped", name)
		}
	}
	if _, _, err := v.Unwrap([]byte("b"), wrapped); !errors.Is(err, ErrSealed) {
		t.Error("a key unwrapped for another record")
	}
}

func TestRotation(t *testing.T) {
	old := open(t, master64(1))
	k, wrapped, _ := old.NewKey([]byte("a"))
	sealed := k.Seal("body", []byte("hello"))

	both := open(t, master64(2)+", "+master64(1))
	got, stale, err := both.Unwrap([]byte("a"), wrapped)
	if err != nil || !stale {
		t.Fatalf("after a rotation: stale %v, %v", stale, err)
	}
	if !bytes.Equal(both.Tags("member", 3, 5)[1], old.Tag("member", 3, 5)) {
		t.Error("a member kept under the old key can't be found")
	}
	// Wrapped again, the old key can be thrown away.
	fresh, stale, err := open(t, master64(2)).Unwrap([]byte("a"), both.Wrap(got))
	if err != nil || stale {
		t.Fatalf("on the new key alone: stale %v, %v", stale, err)
	}
	if plain, err := fresh.Open("body", sealed); err != nil || string(plain) != "hello" {
		t.Fatalf("%q, %v", plain, err)
	}
}

func TestTagsKeepApart(t *testing.T) {
	v := open(t, master64(1))
	seen := map[string]bool{}
	for _, tag := range [][]byte{v.Tag("member", 3, 5), v.Tag("member", 5, 3), v.Tag("member", 3), v.Tag("bar", 3, 5), open(t, master64(2)).Tag("member", 3, 5)} {
		if seen[string(tag)] {
			t.Fatal("two different members share a tag")
		}
		seen[string(tag)] = true
	}
	if !bytes.Equal(v.Tag("member", 3, 5), v.Tag("member", 3, 5)) {
		t.Error("a tag isn't stable")
	}
}
