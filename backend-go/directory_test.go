package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

func directoryTestCert(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

const testBase = "ou=users,dc=example,dc=invalid"

type testDirectoryReply struct {
	startTLS, denyUpgrade             bool
	bindCode, searchCode              int
	accounts                          []string
	entryDN                           string
	referencesBefore, referencesAfter int
	expiredQuery, omitDone            bool
}
type wireObservation struct {
	bind         string
	passwordOK   bool
	base         string
	filter       string
	scope, limit int64
	attrs        []string
}

func ldapTestString(s string) *ber.Packet {
	return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
}
func ldapTestResult(tag ber.Tag, code int) *ber.Packet {
	op := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
	op.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, int64(code), ""))
	op.AppendChild(ldapTestString(""))
	op.AppendChild(ldapTestString(""))
	return op
}
func writeTestLDAP(conn net.Conn, msg *ber.Packet, op *ber.Packet) error {
	pkt := ber.NewSequence("")
	pkt.AppendChild(msg.Children[0])
	pkt.AppendChild(op)
	_, err := conn.Write(pkt.Bytes())
	return err
}
func testSearchEntry(name, dn string) *ber.Packet {
	res := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultEntry, nil, "")
	res.AppendChild(ldapTestString(dn))
	attrs := ber.NewSequence("")
	for _, kv := range [][2]string{{"sAMAccountName", name}, {"displayName", "示例员工"}} {
		a := ber.NewSequence("")
		a.AppendChild(ldapTestString(kv[0]))
		values := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
		values.AppendChild(ldapTestString(kv[1]))
		a.AppendChild(values)
		attrs.AppendChild(a)
	}
	res.AppendChild(attrs)
	return res
}

// A one-connection LDAP peer records only whether the synthetic password
// matched. It will flag a cleartext bind during the upgrade exchange.
func runDirectoryPeer(raw net.Conn, cert tls.Certificate, reply testDirectoryReply) (o wireObservation) {
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(3 * time.Second))
	if reply.startTLS {
		msg, err := ber.ReadPacket(raw)
		if err != nil {
			return
		}
		if msg.Children[1].Tag == ldap.ApplicationBindRequest {
			o.bind = "cleartext"
			return
		}
		if msg.Children[1].Tag != ldap.ApplicationExtendedRequest || string(msg.Children[1].Children[0].ByteValue) != "1.3.6.1.4.1.1466.20037" && msg.Children[1].Children[0].Data.String() != "1.3.6.1.4.1.1466.20037" {
			return
		}
		code := ldap.LDAPResultSuccess
		if reply.denyUpgrade {
			code = ldap.LDAPResultUnavailable
		}
		if writeTestLDAP(raw, msg, ldapTestResult(ldap.ApplicationExtendedResponse, int(code))) != nil {
			return
		}
		if reply.denyUpgrade {
			if m, err := ber.ReadPacket(raw); err == nil && m.Children[1].Tag == ldap.ApplicationBindRequest {
				o.bind = "cleartext"
			}
			return
		}
	}
	conn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if conn.Handshake() != nil {
		return
	}
	msg, err := ber.ReadPacket(conn)
	if err != nil {
		return
	}
	bind := msg.Children[1]
	if bind.Tag != ldap.ApplicationBindRequest {
		return
	}
	o.bind = bind.Children[1].Data.String()
	o.passwordOK = bind.Children[2].Data.String() == " synthetic test password "
	if writeTestLDAP(conn, msg, ldapTestResult(ldap.ApplicationBindResponse, reply.bindCode)) != nil || reply.bindCode != 0 {
		return
	}
	msg, err = ber.ReadPacket(conn)
	if err != nil {
		return
	}
	s := msg.Children[1]
	if s.Tag != ldap.ApplicationSearchRequest {
		return
	}
	o.base = s.Children[0].Data.String()
	o.scope = s.Children[1].Value.(int64)
	o.limit = s.Children[3].Value.(int64)
	o.filter, _ = ldap.DecompileFilter(s.Children[6])
	for _, a := range s.Children[7].Children {
		o.attrs = append(o.attrs, a.Data.String())
	}
	if reply.expiredQuery {
		var data [1]byte
		_, _ = conn.Read(data[:]) // released by request deadline or cancellation
		return
	}
	dn := reply.entryDN
	if dn == "" {
		dn = "cn=Employee," + testBase
	}
	writeReference := func() bool {
		ref := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultReference, nil, "")
		ref.AppendChild(ldapTestString("ldaps://other.invalid"))
		return writeTestLDAP(conn, msg, ref) == nil
	}
	for i := 0; i < reply.referencesBefore; i++ {
		if !writeReference() {
			return
		}
	}
	for _, v := range reply.accounts {
		if writeTestLDAP(conn, msg, testSearchEntry(v, dn)) != nil {
			return
		}
	}
	for i := 0; i < reply.referencesAfter; i++ {
		if !writeReference() {
			return
		}
	}
	if reply.omitDone {
		return
	}
	_ = writeTestLDAP(conn, msg, ldapTestResult(ldap.ApplicationSearchResultDone, reply.searchCode))
	return
}

func TestDirectoryAuth(t *testing.T) {
	cert, ca := directoryTestCert(t)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, ca, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		reply      testDirectoryReply
		tlsFailure string
		want       string
		expectBind bool
	}{
		{"ldaps", testDirectoryReply{accounts: []string{"Employee"}}, "", "ok", true},
		{"starttls", testDirectoryReply{startTLS: true, accounts: []string{"Employee"}}, "", "ok", true},
		{"untrusted CA", testDirectoryReply{}, "ca", "service", false},
		{"wrong host", testDirectoryReply{startTLS: true}, "host", "service", false},
		{"upgrade refused", testDirectoryReply{startTLS: true, denyUpgrade: true}, "", "service", false},
		{"incorrect credentials", testDirectoryReply{bindCode: 49}, "", "denied", true},
		{"bind unavailable", testDirectoryReply{bindCode: 52}, "", "service", true},
		{"no identity", testDirectoryReply{}, "", "denied", true},
		{"multiple matches", testDirectoryReply{accounts: []string{"Employee", "Employee"}}, "", "denied", true},
		{"partial result", testDirectoryReply{accounts: []string{"Employee"}, searchCode: 4}, "", "denied", true},
		{"search failed", testDirectoryReply{accounts: []string{"Employee"}, searchCode: 50}, "", "service", true},
		{"employee with three references", testDirectoryReply{accounts: []string{"Employee"}, referencesBefore: 1, referencesAfter: 2}, "", "ok", true},
		{"references only", testDirectoryReply{referencesAfter: 3}, "", "denied", true},
		{"references and ambiguous identity", testDirectoryReply{accounts: []string{"Employee", "Employee"}, referencesBefore: 1}, "", "denied", true},
		{"references and partial result", testDirectoryReply{accounts: []string{"Employee"}, referencesAfter: 3, searchCode: 4}, "", "denied", true},
		{"references and failed search", testDirectoryReply{accounts: []string{"Employee"}, referencesAfter: 3, searchCode: 50}, "", "service", true},
		{"references without done", testDirectoryReply{accounts: []string{"Employee"}, referencesAfter: 3, omitDone: true}, "", "service", true},
		{"identity mismatch", testDirectoryReply{accounts: []string{"other"}}, "", "denied", true},
		{"out of scope", testDirectoryReply{accounts: []string{"Employee"}, entryDN: "cn=Employee,dc=outside,dc=invalid"}, "", "denied", true},
		{"search deadline", testDirectoryReply{expiredQuery: true}, "", "service", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			scheme := "ldaps"
			if tc.reply.startTLS {
				scheme = "ldap"
			}
			t.Setenv("LDAP_URL", scheme+"://"+ln.Addr().String())
			t.Setenv("LDAP_BASE_DN", testBase)
			t.Setenv("LDAP_BIND_FORMAT", "{username}@example.invalid")
			t.Setenv("LDAP_START_TLS", fmt.Sprint(tc.reply.startTLS))
			t.Setenv("LDAP_CA_FILE", caFile)
			client, err := loadDirectoryConfig()
			if err != nil {
				t.Fatal(err)
			}
			if tc.tlsFailure == "ca" {
				client.tlsConfig.RootCAs = x509.NewCertPool()
			}
			if tc.tlsFailure == "host" {
				client.tlsConfig.ServerName = "mismatch.invalid"
			}
			observed := make(chan wireObservation, 1)
			go func() {
				raw, e := ln.Accept()
				if e != nil {
					observed <- wireObservation{}
					return
				}
				observed <- runDirectoryPeer(raw, cert, tc.reply)
			}()
			window := 2 * time.Second
			if tc.reply.expiredQuery {
				window = 400 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), window)
			defer cancel()
			id, err := client.Authenticate(ctx, "employee", " synthetic test password ")
			switch tc.want {
			case "ok":
				if err != nil || id.Username != "Employee" || id.DisplayName != "示例员工" {
					t.Fatalf("valid identity rejected: %v", err)
				}
			case "service":
				if err == nil || errors.Is(err, errDirectoryDenied) {
					t.Fatalf("wanted service error, got %v", err)
				}
			case "denied":
				if !errors.Is(err, errDirectoryDenied) {
					t.Fatalf("wanted rejection, got %v", err)
				}
			}
			if err != nil && id.Username != "" {
				t.Fatal("error returned an identity")
			}
			o := <-observed
			if tc.expectBind {
				if o.bind != "employee@example.invalid" || !o.passwordOK {
					t.Fatal("employee bind was missing or changed")
				}
			} else if o.bind != "" {
				t.Fatal("unexpected bind")
			}
			if tc.want == "ok" && (o.base != testBase || o.scope != ldap.ScopeWholeSubtree || o.limit != 2 || !strings.EqualFold(o.filter, "(&(objectClass=user)(sAMAccountName=employee))") || strings.Join(o.attrs, ",") != "sAMAccountName,displayName") {
				t.Fatalf("incorrect search: %+v", o)
			}
		})
	}
}

func TestDirectoryConfigAndEmptyPassword(t *testing.T) {
	for _, k := range []string{"LDAP_URL", "LDAP_BASE_DN", "LDAP_BIND_FORMAT", "LDAP_START_TLS", "LDAP_CA_FILE", "LDAP_TLS_ALLOW_LEGACY_SIGNATURES"} {
		t.Setenv(k, "")
	}
	c, err := loadDirectoryConfig()
	if err != nil || c != nil {
		t.Fatal("empty config")
	}
	t.Setenv("LDAP_URL", "ldaps://dc.example.invalid")
	t.Setenv("LDAP_BASE_DN", testBase)
	t.Setenv("LDAP_BIND_FORMAT", "{username}@example.invalid")
	c, err = loadDirectoryConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("invalid legacy switch", func(t *testing.T) {
		t.Setenv("LDAP_TLS_ALLOW_LEGACY_SIGNATURES", "maybe")
		if _, err := loadDirectoryConfig(); err == nil {
			t.Fatal("accepted invalid legacy TLS configuration")
		}
	})
	t.Run("openssl only required when enabled", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, err := loadDirectoryConfig(); err != nil {
			t.Fatal("standard certificate verification unexpectedly requires openssl")
		}
		t.Setenv("LDAP_TLS_ALLOW_LEGACY_SIGNATURES", "true")
		if _, err := loadDirectoryConfig(); err == nil {
			t.Fatal("accepted legacy configuration without a verifier")
		}
	})
	for _, login := range [][2]string{{"employee", ""}, {"zz@example.invalid", "test"}, {"u*", "test"}} {
		if _, err := c.Authenticate(context.Background(), login[0], login[1]); !errors.Is(err, errDirectoryDenied) {
			t.Fatal("invalid form reached the directory")
		}
	}
	for _, kv := range [][2]string{{"LDAP_URL", "ldap://dc.example.invalid"}, {"LDAP_URL", "ldaps://u@dc.example.invalid"}, {"LDAP_URL", "ldaps://dc.example.invalid:65536"}, {"LDAP_BASE_DN", "garbage"}, {"LDAP_BIND_FORMAT", "cn={username}{username}"}, {"LDAP_BIND_FORMAT", "{user}"}, {"LDAP_START_TLS", "bad"}, {"LDAP_START_TLS", "true"}, {"LDAP_CA_FILE", "/does-not-exist"}} {
		t.Run(kv[0]+kv[1], func(t *testing.T) {
			t.Setenv(kv[0], kv[1])
			if _, err := loadDirectoryConfig(); err == nil {
				t.Error("accepted invalid configuration")
			}
		})
	}
}

func TestLoginLimiter(t *testing.T) {
	var limiter loginLimiter
	var group sync.WaitGroup
	reservations := make(chan func(bool), maxAccountFailures*2)
	for i := 0; i < 2*maxAccountFailures; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			finish, _ := limiter.begin("Alice", fmt.Sprint(i))
			if finish != nil {
				reservations <- finish
			}
		}(i)
	}
	group.Wait()
	close(reservations)
	if len(reservations) != maxAccountFailures {
		t.Fatal("concurrent account limit")
	}
	for finish := range reservations {
		finish(false)
	}
	for i := 0; i < maxAccountFailures; i++ {
		finish, wait := limiter.begin("ALICE", "same")
		if finish == nil || wait > 0 {
			t.Fatal("non-auth failures consumed capacity")
		}
		finish(true)
	}
	if f, wait := limiter.begin("alice", "different"); f != nil || wait <= 0 {
		t.Fatal("case-insensitive account limit")
	}
	for i := maxAccountFailures; i < maxAddressFailures; i++ {
		f, _ := limiter.begin(fmt.Sprint(i), "same")
		if f == nil {
			t.Fatal("IP throttled early")
		}
		f(true)
	}
	if f, wait := limiter.begin("another", "same"); f != nil || wait <= 0 {
		t.Fatal("IP limit")
	}
	for _, b := range limiter.buckets {
		for i := range b.failures {
			b.failures[i] = time.Now().Add(-2 * loginWindow)
		}
	}
	f, wait := limiter.begin("alice", "same")
	if f == nil || wait > 0 {
		t.Fatal("expired failures did not clear")
	}
	f(false)
}

func TestDirectoryPreflightNoBind(t *testing.T) {
	cert, ca := directoryTestCert(t)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, ca, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUDIT_AUTH_MODE", "ad")
	t.Setenv("LDAP_BASE_DN", testBase)
	t.Setenv("LDAP_BIND_FORMAT", "{username}@example.invalid")
	t.Setenv("LDAP_CA_FILE", caFile)
	for _, startTLS := range []bool{false, true} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		scheme := "ldaps"
		if startTLS {
			scheme = "ldap"
		}
		t.Setenv("LDAP_URL", scheme+"://"+ln.Addr().String())
		t.Setenv("LDAP_START_TLS", fmt.Sprint(startTLS))
		done := make(chan wireObservation, 1)
		go func() {
			raw, err := ln.Accept()
			if err != nil {
				done <- wireObservation{}
				return
			}
			done <- runDirectoryPeer(raw, cert, testDirectoryReply{startTLS: startTLS})
		}()
		err = checkDirectoryTLS(context.Background())
		_ = ln.Close()
		observation := <-done
		if err != nil || observation.bind != "" {
			t.Fatalf("preflight must establish trusted TLS without sending credentials: %v", err)
		}
	}
}
