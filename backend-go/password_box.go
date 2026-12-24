package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
)

const (
	passwordChallengeTTL   = 2 * time.Minute
	passwordChallengeLimit = 4096
	passwordChallengePerIP = 64
	passwordRequestLimit   = 32 << 10
)

type passwordReservation struct {
	ip    string
	until time.Time
}

type passwordChallenges struct {
	mu              sync.Mutex
	public, private *[32]byte
	issued          map[[24]byte]passwordReservation
	byIP            map[string]int
	nextSweep       time.Time
}

// Called with p.mu held. Both quotas are released as soon as an entry leaves.
func (p *passwordChallenges) remove(nonce [24]byte, entry passwordReservation) {
	delete(p.issued, nonce)
	p.byIP[entry.ip]--
	if p.byIP[entry.ip] == 0 {
		delete(p.byIP, entry.ip)
	}
}

func (p *passwordChallenges) issue(ip string, now time.Time) (nonce [24]byte, public *[32]byte, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.public == nil {
		var err error
		p.public, p.private, err = box.GenerateKey(rand.Reader)
		must(err)
		p.issued = make(map[[24]byte]passwordReservation)
		p.byIP = make(map[string]int)
	}
	if !now.Before(p.nextSweep) {
		for key, entry := range p.issued {
			if !now.Before(entry.until) {
				p.remove(key, entry)
			}
		}
		p.nextSweep = now.Add(time.Second)
	}
	if len(p.issued) >= passwordChallengeLimit || p.byIP[ip] >= passwordChallengePerIP {
		return nonce, nil, false
	}
	for {
		_, err := rand.Read(nonce[:])
		must(err)
		if _, found := p.issued[nonce]; !found {
			break
		}
	}
	p.issued[nonce] = passwordReservation{ip, now.Add(passwordChallengeTTL)}
	p.byIP[ip]++
	return nonce, p.public, true
}

func (p *passwordChallenges) consume(nonce [24]byte, now time.Time) *[32]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, found := p.issued[nonce]
	if !found {
		return nil
	}
	p.remove(nonce, entry)
	if !now.Before(entry.until) {
		return nil
	}
	return p.private
}

func (s *Server) passwordChallenge(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	nonce, public, okIssued := s.passwordBoxes.issue(c.ClientIP(), time.Now())
	if !okIssued {
		c.Header("Retry-After", "1")
		reject(429, "password_challenge_limit", "待用密码挑战过多，请稍后重试")
	}
	ok(c, M{"challenge": base64.StdEncoding.EncodeToString(nonce[:]), "server_public_key": base64.StdEncoding.EncodeToString(public[:])})
}

func invalidPasswordEnvelope() {
	reject(422, "invalid_password_envelope", "密码密文无效或已过期，请重新提交")
}

// Decode exactly one object. Duplicate fields are ambiguous across JSON
// implementations, including when the two names use different escape forms.
func passwordObject(raw []byte) map[string]json.RawMessage {
	if !utf8.Valid(raw) {
		invalidPasswordEnvelope()
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		invalidPasswordEnvelope()
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			invalidPasswordEnvelope()
		}
		var value json.RawMessage
		if _, duplicate := fields[key]; duplicate || dec.Decode(&value) != nil {
			invalidPasswordEnvelope()
		}
		fields[key] = value
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		invalidPasswordEnvelope()
	}
	if _, err := dec.Token(); err != io.EOF {
		invalidPasswordEnvelope()
	}
	return fields
}

func passwordField(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" {
		invalidPasswordEnvelope()
	}
	return value
}

func passwordBytes(encoded string, length int) []byte {
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || (length > 0 && len(raw) != length) || base64.StdEncoding.EncodeToString(raw) != encoded {
		invalidPasswordEnvelope()
	}
	return raw
}

func passwordParams(fields map[string]json.RawMessage) M {
	out := M{}
	for k, raw := range fields {
		var value any
		if json.Unmarshal(raw, &value) != nil {
			invalidPasswordEnvelope()
		}
		out[k] = value
	}
	return out
}

func (s *Server) passwordBody(c *gin.Context) M {
	c.Header("Cache-Control", "no-store")
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, passwordRequestLimit))
	var over *http.MaxBytesError
	if errors.As(err, &over) {
		reject(413, "password_request_too_large", "密码请求超过大小限制")
	}
	if err != nil {
		invalidPasswordEnvelope()
	}
	defer clear(raw)
	outer := passwordObject(raw)
	if outer["challenge"] == nil && outer["client_public_key"] == nil && outer["ciphertext"] == nil {
		// Forwarded headers do not protect the immediate socket carrying this password.
		if c.Request.TLS == nil {
			reject(422, "password_envelope_required", "通过 HTTP 提交密码须使用一次性密码密文")
		}
		return passwordParams(outer)
	}
	envelopeFields := 3
	var username *string
	if rawName, present := outer["username"]; present {
		if err := json.Unmarshal(rawName, &username); err != nil || username == nil {
			invalidPasswordEnvelope()
		}
		envelopeFields++
	}
	if len(outer) != envelopeFields {
		invalidPasswordEnvelope()
	}
	challenge := passwordField(outer["challenge"])
	nonce := [24]byte(passwordBytes(challenge, 24))
	client := [32]byte(passwordBytes(passwordField(outer["client_public_key"]), 32))
	ciphertext := passwordBytes(passwordField(outer["ciphertext"]), 0)
	if len(ciphertext) <= box.Overhead {
		invalidPasswordEnvelope()
	}
	private := s.passwordBoxes.consume(nonce, time.Now())
	if private == nil {
		invalidPasswordEnvelope()
	}
	// NaCl's legacy ScalarMult doesn't report low-order peer keys.
	shared, err := curve25519.X25519(private[:], client[:])
	if err != nil {
		invalidPasswordEnvelope()
	}
	clear(shared)
	plain, authentic := box.Open(nil, ciphertext, &nonce, &client, private)
	if !authentic {
		invalidPasswordEnvelope()
	}
	defer clear(plain)
	inner := passwordObject(plain)
	if len(inner) != envelopeFields || passwordField(inner["challenge"]) != challenge ||
		passwordField(inner["action"]) != c.Request.Method+" "+c.Request.URL.Path {
		invalidPasswordEnvelope()
	}
	params := passwordParams(passwordObject(inner["body"]))
	if username != nil {
		// The authenticated digest binds the cleartext account to this password.
		sum := sha512.Sum512([]byte(*username))
		_, duplicate := params["username"]
		if duplicate || passwordField(inner["username_hash"]) != base64.StdEncoding.EncodeToString(sum[:]) {
			invalidPasswordEnvelope()
		}
		params["username"] = *username
	}
	return params
}
