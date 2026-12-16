package laneshift

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrDecrypt is returned when a payload cannot be decrypted with any known key.
var ErrDecrypt = errors.New("laneshift: could not decrypt payload")

// Encrypter is a port of Illuminate\Encryption\Encrypter, supporting
// AES-128/256-CBC (HMAC-SHA256) and AES-128/256-GCM, plus previous keys.
type Encrypter struct {
	keys [][]byte // current key first, then APP_PREVIOUS_KEYS
	// GCM makes Encrypt write AES-GCM, for apps whose app.cipher is one. Decrypt reads both.
	GCM bool
}

// ParseKey decodes a Laravel key ("base64:..." or raw).
func ParseKey(k string) ([]byte, error) {
	if strings.HasPrefix(k, "base64:") {
		b, err := base64.StdEncoding.DecodeString(k[len("base64:"):])
		if err != nil {
			return nil, fmt.Errorf("laneshift: bad APP_KEY: %w", err)
		}
		k = string(b)
	}
	if len(k) != 16 && len(k) != 32 {
		return nil, errors.New("laneshift: APP_KEY must be 16 or 32 bytes")
	}
	return []byte(k), nil
}

// NewEncrypter builds an Encrypter from the current key and optional previous keys.
func NewEncrypter(key string, previous ...string) (*Encrypter, error) {
	e := &Encrypter{}
	for _, k := range append([]string{key}, previous...) {
		b, err := ParseKey(k)
		if err != nil {
			return nil, err
		}
		e.keys = append(e.keys, b)
	}
	return e, nil
}

// Keys returns the raw keys (current first); used for cookie value prefixes.
func (e *Encrypter) Keys() [][]byte { return e.keys }

type encPayload struct {
	IV    string `json:"iv"`
	Value string `json:"value"`
	MAC   string `json:"mac"`
	Tag   string `json:"tag,omitempty"`
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// parsePayload is Encrypter::getJsonPayload + validPayload, then the decoding decrypt() does.
// Keys are case-sensitive and base64 is read as PHP reads it.
func parsePayload(payload string) (p encPayload, iv, val, tag []byte, ok bool) {
	var m map[string]any
	if json.Unmarshal(phpBase64(payload), &m) != nil {
		return
	}
	var isStr [3]bool
	p.IV, isStr[0] = m["iv"].(string)
	p.Value, isStr[1] = m["value"].(string)
	p.MAC, isStr[2] = m["mac"].(string)
	if isStr != [3]bool{true, true, true} {
		return
	}
	if t := m["tag"]; t != nil {
		if p.Tag, ok = t.(string); !ok {
			return
		}
	}
	if p.Tag == "0" { // empty("0")
		p.Tag = ""
	}
	want := aes.BlockSize
	if p.Tag != "" {
		want, tag = 12, phpBase64(p.Tag)
		if len(tag) != 16 {
			return p, nil, nil, nil, false
		}
	}
	strict, good := phpBase64Strict(p.IV)
	if !good || len(strict) != want {
		return p, nil, nil, nil, false
	}
	return p, strict, phpBase64(p.Value), tag, true
}

// Decrypt returns the raw plaintext (which is serialize()d if the producer
// used serialization; see DecryptString/Unserialize helpers).
func (e *Encrypter) Decrypt(payload string) ([]byte, error) {
	p, iv, val, tag, ok := parsePayload(payload)
	if !ok {
		return nil, ErrDecrypt
	}
	for _, key := range e.keys {
		blk, err := aes.NewCipher(key)
		if err != nil {
			continue
		}
		if p.Tag != "" { // GCM
			g, err := cipher.NewGCM(blk)
			if err != nil {
				continue
			}
			if pt, err := g.Open([]byte{}, iv, append(append([]byte{}, val...), tag...), nil); err == nil {
				return pt, nil
			}
			continue
		}
		// hash_equals on the hex text: an upper-cased MAC is not the MAC
		if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(hmacSHA256(key, p.IV+p.Value))), []byte(p.MAC)) != 1 {
			continue
		}
		if len(val) == 0 || len(val)%aes.BlockSize != 0 {
			continue
		}
		pt := make([]byte, len(val))
		cipher.NewCBCDecrypter(blk, iv).CryptBlocks(pt, val)
		pad := int(pt[len(pt)-1])
		if pad == 0 || pad > aes.BlockSize || !bytes.HasSuffix(pt, bytes.Repeat([]byte{byte(pad)}, pad)) {
			continue
		}
		return pt[:len(pt)-pad], nil
	}
	return nil, ErrDecrypt
}

// Encrypt encrypts plaintext with the current key (AES-CBC, Laravel's default
// cipher, unless GCM is set), producing a payload Laravel's Encrypter::decrypt
// accepts. The caller serializes first if the consumer expects a serialized value.
func (e *Encrypter) Encrypt(plain []byte) (string, error) {
	key := e.keys[0]
	blk, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	if e.GCM {
		g, err := cipher.NewGCM(blk)
		if err != nil {
			return "", err
		}
		iv := make([]byte, g.NonceSize())
		if _, err := rand.Read(iv); err != nil {
			return "", err
		}
		out := g.Seal(nil, iv, plain, nil)
		ct, tag := out[:len(out)-g.Overhead()], out[len(out)-g.Overhead():]
		b64 := base64.StdEncoding.EncodeToString
		j, _ := json.Marshal(encPayload{IV: b64(iv), Value: b64(ct), Tag: b64(tag)})
		return b64(j), nil
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(ct, padded)
	p := encPayload{
		IV:    base64.StdEncoding.EncodeToString(iv),
		Value: base64.StdEncoding.EncodeToString(ct),
	}
	p.MAC = hex.EncodeToString(hmacSHA256(key, p.IV+p.Value))
	j, _ := json.Marshal(p)
	return base64.StdEncoding.EncodeToString(j), nil
}

// CookieValuePrefix is Illuminate\Cookie\CookieValuePrefix::create.
func CookieValuePrefix(cookieName string, key []byte) string {
	m := hmac.New(sha1.New, key)
	m.Write([]byte(cookieName + "v2"))
	return hex.EncodeToString(m.Sum(nil)) + "|"
}

// DecryptCookie decrypts an encrypted Laravel cookie value (already
// URL-decoded), validates the HMAC value prefix against every known key and
// returns the plain cookie value. Legacy serialized cookies (s:N:"...";) are
// accepted too.
func (e *Encrypter) DecryptCookie(name, value string) (string, error) {
	pt, err := e.Decrypt(value)
	if err != nil {
		return "", err
	}
	s := string(pt)
	if strings.HasPrefix(s, "s:") {
		if v, err := PHPUnserialize(pt); err == nil {
			if str, ok := v.(string); ok {
				s = str
			}
		}
	}
	if len(s) < 41 {
		return "", ErrDecrypt
	}
	for _, key := range e.keys {
		if strings.HasPrefix(s, CookieValuePrefix(name, key)) {
			return s[41:], nil
		}
	}
	return "", ErrDecrypt
}

// EncryptCookie produces the value Laravel's EncryptCookies middleware would.
func (e *Encrypter) EncryptCookie(name, value string) (string, error) {
	return e.Encrypt([]byte(CookieValuePrefix(name, e.keys[0]) + value))
}
