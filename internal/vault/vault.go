// Package vault is encryption at rest for what a member trusts skua with.
//
// Every record has a random key of its own, which seals everything in it
// with AES-256-GCM. That key is kept beside the record, itself sealed by a
// master key the database never holds, so a copy of the database alone
// opens nothing, and a record whose sealed key is gone can't be opened by
// anyone. Members are looked up by a keyed hash, never by their ID.
//
// It is not end to end: whoever holds both the database and the master key
// can read a record, as skua herself must to show it.
package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const (
	keySize = 32
	// markSize is how much of a master key's fingerprint leads what it
	// sealed, so the right one is picked after a rotation.
	markSize = 4
)

// ErrSealed is anything that won't open: the wrong key, a changed byte, or
// a value moved from the record or slot it was sealed for. It never says
// which.
var ErrSealed = errors.New("vault: can't be opened")

type master struct {
	mark []byte
	wrap cipher.AEAD
	tag  []byte
}

// Vault holds the master keys, the current one first. Safe for concurrent
// use.
type Vault struct{ masters []master }

// New reads master keys from spec: 32 random bytes each in base64, comma
// separated, newest first. An older key only opens what it sealed.
func New(spec string) (*Vault, error) {
	v := &Vault{}
	for i, s := range strings.Split(spec, ",") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
		if err != nil || len(raw) != keySize {
			// The value is a secret, so the error names only its place.
			return nil, fmt.Errorf("vault: master key %d is not 32 bytes in base64", i+1)
		}
		if bytes.Equal(raw, make([]byte, keySize)) {
			return nil, fmt.Errorf("vault: master key %d is all zeros", i+1)
		}
		var m master
		var wrap []byte
		for _, d := range []struct {
			out  *[]byte
			info string
			n    int
		}{{&wrap, "wrap", keySize}, {&m.tag, "tag", keySize}, {&m.mark, "mark", markSize}} {
			if *d.out, err = hkdf.Key(sha256.New, raw, nil, "skua/vault/v1/"+d.info, d.n); err != nil {
				return nil, err
			}
		}
		if m.wrap, err = gcm(wrap); err != nil {
			return nil, err
		}
		v.masters = append(v.masters, m)
	}
	return v, nil
}

func gcm(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// A fresh random nonce leads each sealed value. A record's key seals a
	// few thousand values at most, far below where random nonces collide.
	return cipher.NewGCMWithRandomNonce(b)
}

// Tag is what a member is looked up by: a keyed hash of ids under the
// current master key. Without that key nobody can test a guess at it.
func (v *Vault) Tag(use string, ids ...uint64) []byte { return v.masters[0].hash(use, ids) }

// Tags is Tag under every master key, current first, to find a record
// made before a rotation.
func (v *Vault) Tags(use string, ids ...uint64) [][]byte {
	out := make([][]byte, len(v.masters))
	for i, m := range v.masters {
		out[i] = m.hash(use, ids)
	}
	return out
}

func (m master) hash(use string, ids []uint64) []byte {
	h := hmac.New(sha256.New, m.tag)
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(use))))
	h.Write([]byte(use))
	for _, id := range ids {
		h.Write(binary.BigEndian.AppendUint64(nil, id))
	}
	return h.Sum(nil)
}

// Key is one record's own key.
type Key struct {
	record []byte
	raw    []byte
	aead   cipher.AEAD
}

// NewKey makes the key of a new record, and the sealed form to keep.
func (v *Vault) NewKey(record []byte) (*Key, []byte, error) {
	raw := make([]byte, keySize)
	rand.Read(raw) // crypto/rand never fails: it crashes the process instead
	k, err := newKey(record, raw)
	if err != nil {
		return nil, nil, err
	}
	return k, v.Wrap(k), nil
}

func newKey(record, raw []byte) (*Key, error) {
	a, err := gcm(raw)
	if err != nil {
		return nil, err
	}
	return &Key{record: bytes.Clone(record), raw: raw, aead: a}, nil
}

// Wrap seals k under the current master key.
func (v *Vault) Wrap(k *Key) []byte {
	m := v.masters[0]
	return m.wrap.Seal(bytes.Clone(m.mark), nil, k.raw, bind(k.record, "key"))
}

// Unwrap opens record's sealed key. Stale is whether an older master key
// sealed it, so it should be kept again as Wrap gives it.
func (v *Vault) Unwrap(record, sealed []byte) (k *Key, stale bool, err error) {
	if len(sealed) < markSize {
		return nil, false, ErrSealed
	}
	for i, m := range v.masters {
		if !bytes.Equal(m.mark, sealed[:markSize]) {
			continue
		}
		raw, err := m.wrap.Open(nil, nil, sealed[markSize:], bind(record, "key"))
		if err != nil {
			return nil, false, ErrSealed
		}
		k, err := newKey(record, raw)
		return k, i > 0, err
	}
	return nil, false, ErrSealed
}

// Seal encrypts plain for one slot of k's record. It opens only there: the
// same bytes put in another slot or another record are refused.
func (k *Key) Seal(slot string, plain []byte) []byte {
	return k.aead.Seal(nil, nil, plain, bind(k.record, slot))
}

// Open is what Seal was given.
func (k *Key) Open(slot string, sealed []byte) ([]byte, error) {
	plain, err := k.aead.Open(nil, nil, sealed, bind(k.record, slot))
	if err != nil {
		return nil, ErrSealed
	}
	return plain, nil
}

// bind is the associated data: the record's length first, so no record and
// slot run together into another pair.
func bind(record []byte, slot string) []byte {
	out := binary.BigEndian.AppendUint64(nil, uint64(len(record)))
	return append(append(out, record...), slot...)
}
