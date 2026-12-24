package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Only the selected certificate uses SHA-1. The TLS handshake uses a modern
// signature, isolating the field failure to certificate path validation.
func legacyDirectoryChain(t *testing.T, weakAt int, expiredIssuer bool, usage x509.ExtKeyUsage) (tls.Certificate, []byte) {
	t.Helper()
	now := time.Now()
	var issuer *x509.Certificate
	var signer *rsa.PrivateKey
	var roots, intermediate []byte
	for i, name := range []string{"Root", "Issuing CA", "Directory"} {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{
			SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: name},
			NotBefore: now.Add(-2 * time.Hour), NotAfter: now.Add(time.Hour),
			IsCA: i < 2, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		}
		if template.IsCA {
			template.KeyUsage |= x509.KeyUsageCertSign
		}
		if i == weakAt {
			template.SignatureAlgorithm = x509.SHA1WithRSA
		}
		switch i {
		case 0:
			issuer, signer = template, key
		case 1:
			if expiredIssuer {
				template.NotAfter = now.Add(-time.Hour)
			}
		case 2:
			template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
			template.ExtKeyUsage = []x509.ExtKeyUsage{usage}
		}
		der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			return tls.Certificate{Certificate: [][]byte{der, intermediate}, PrivateKey: key}, roots
		}
		if i == 0 {
			roots = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		} else {
			intermediate = der
		}
		issuer, err = x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		signer = key
	}
	panic("missing test leaf")
}

func TestDirectoryLegacySignatures(t *testing.T) {
	cert, roots := legacyDirectoryChain(t, 1, false, x509.ExtKeyUsageServerAuth)
	leaf, leafRoots := legacyDirectoryChain(t, 2, false, x509.ExtKeyUsageServerAuth)
	expired, expiredRoots := legacyDirectoryChain(t, 1, true, x509.ExtKeyUsageServerAuth)
	clientOnly, clientRoots := legacyDirectoryChain(t, 1, false, x509.ExtKeyUsageClientAuth)
	untrusted := cert
	rootBlock, _ := pem.Decode(roots)
	untrusted.Certificate = append(append([][]byte(nil), cert.Certificate...), rootBlock.Bytes)
	t.Setenv("AUDIT_AUTH_MODE", "ad")
	t.Setenv("LDAP_BASE_DN", testBase)
	t.Setenv("LDAP_BIND_FORMAT", "{username}@example.invalid")
	for _, tc := range []struct {
		name, flag              string
		server                  tls.Certificate
		ca                      []byte
		startTLS, preflight, ok bool
	}{
		{"default rejects", "", cert, roots, false, true, false},
		{"disabled rejects", "false", cert, roots, true, false, false},
		{"LDAPS preflight", "true", cert, roots, false, true, true},
		{"StartTLS preflight", "true", cert, roots, true, true, true},
		{"LDAPS login", "true", cert, roots, false, false, true},
		{"StartTLS login", "true", cert, roots, true, false, true},
		{"SHA-1 leaf", "true", leaf, leafRoots, false, false, true},
		{"other CA", "true", untrusted, expiredRoots, false, false, false},
		{"expired CA", "true", expired, expiredRoots, true, false, false},
		{"client purpose", "true", clientOnly, clientRoots, false, false, false},
		{"wrong name", "true", cert, roots, false, false, false},
		{"refused upgrade", "true", cert, roots, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			scheme := "ldaps"
			if tc.startTLS {
				scheme = "ldap"
			}
			caFile := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(caFile, tc.ca, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("LDAP_URL", scheme+"://"+ln.Addr().String())
			t.Setenv("LDAP_CA_FILE", caFile)
			t.Setenv("LDAP_START_TLS", strconv.FormatBool(tc.startTLS))
			t.Setenv("LDAP_TLS_ALLOW_LEGACY_SIGNATURES", tc.flag)
			seen := make(chan wireObservation, 1)
			go func() {
				raw, err := ln.Accept()
				if err != nil {
					seen <- wireObservation{}
					return
				}
				seen <- runDirectoryPeer(raw, tc.server, testDirectoryReply{
					startTLS: tc.startTLS, denyUpgrade: tc.name == "refused upgrade", accounts: []string{"Employee"},
				})
			}()
			if tc.preflight {
				err = checkDirectoryTLS(context.Background())
			} else {
				d, parseErr := loadDirectoryConfig()
				if parseErr != nil {
					t.Fatal(parseErr)
				}
				if tc.name == "wrong name" {
					d.tlsConfig.ServerName = "wrong.example.invalid"
				}
				var id directoryIdentity
				id, err = d.Authenticate(context.Background(), "employee", " synthetic test password ")
				if tc.ok && id.Username != "Employee" {
					t.Errorf("unexpected directory identity: %v", err)
				}
			}
			ln.Close()
			o := <-seen
			if (err == nil) != tc.ok || (o.bind != "") != (tc.ok && !tc.preflight) {
				t.Fatalf("success=%t bind=%t error=%v", err == nil, o.bind != "", err)
			}
		})
	}
}
