package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func directoryLegacyEnabled() (bool, error) {
	enabled, err := strconv.ParseBool(strings.TrimSpace(env("LDAP_TLS_ALLOW_LEGACY_SIGNATURES", "false")))
	if err != nil {
		return false, errors.New("LDAP_TLS_ALLOW_LEGACY_SIGNATURES 必须为布尔值")
	}
	return enabled, nil
}

type directoryLegacyVerifier struct {
	openssl            string
	caPEM              []byte
	authLevelOption    bool
	partialChainOption bool
}

var errLegacyDirectoryChain = errors.New("域控旧签名证书链校验失败，请核对 CA、证书用途和有效期")

// go-ldap flattens the TLS error for StartTLS. Return only fixed diagnostics.
func (d *directoryClient) legacyTLSError(err error) error {
	if strings.Contains(err.Error(), errLegacyDirectoryChain.Error()) {
		return errLegacyDirectoryChain
	}
	if d.legacyVerifier == nil && strings.Contains(err.Error(), "cannot verify signature: insecure algorithm SHA1") {
		return errors.New("域控证书使用旧 SHA-1 签名，请核对 CA 及 LDAP_TLS_ALLOW_LEGACY_SIGNATURES 配置")
	}
	return nil
}

func newDirectoryLegacyVerifier(ca []byte) (*directoryLegacyVerifier, error) {
	path, err := exec.LookPath("openssl")
	if err != nil {
		return nil, errors.New("域控旧签名兼容需要 openssl verify，请检查服务的 PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), directoryTimeout)
	defer cancel()
	// Older verify implementations have no -auth_level. Their normal verifier
	// may already accept SHA-1. Both paths require an unqualified success.
	help, _ := exec.CommandContext(ctx, path, "verify", "-help").CombinedOutput()
	if ctx.Err() != nil || !bytes.Contains(help, []byte("-purpose")) {
		return nil, errors.New("无法使用 openssl verify 校验域控证书")
	}
	return &directoryLegacyVerifier{
		openssl: path, caPEM: ca,
		authLevelOption:    bytes.Contains(help, []byte("-auth_level")),
		partialChainOption: bytes.Contains(help, []byte("-partial_chain")),
	}, nil
}

func (v *directoryLegacyVerifier) forConnection(ctx context.Context, standard *tls.Config) *tls.Config {
	cfg := standard.Clone()
	// Replace the built-in verifier only on this LDAP connection. The callback
	// always verifies the peer before a handshake can complete or a bind can run.
	cfg.InsecureSkipVerify = true
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		peers := state.PeerCertificates
		if len(peers) == 0 {
			return errors.New("域控未提供证书")
		}
		leaf := peers[0]
		if err := leaf.VerifyHostname(standard.ServerName); err != nil {
			return err
		}
		intermediates := x509.NewCertPool()
		legacy := false
		for i, cert := range peers {
			if i > 0 {
				intermediates.AddCert(cert)
			}
			switch cert.SignatureAlgorithm {
			case x509.SHA1WithRSA, x509.ECDSAWithSHA1:
				legacy = true
			}
		}
		_, err := leaf.Verify(x509.VerifyOptions{DNSName: standard.ServerName, Roots: standard.RootCAs, Intermediates: intermediates})
		var unknownCA x509.UnknownAuthorityError
		if err == nil || !legacy || !errors.As(err, &unknownCA) {
			return err
		}
		return v.verifyChain(ctx, peers)
	}
	return cfg
}

func (v *directoryLegacyVerifier) verifyChain(ctx context.Context, peers []*x509.Certificate) error {
	dir, err := os.MkdirTemp("", "audit-ldap-")
	if err != nil {
		return errors.New("无法创建域控证书校验临时目录")
	}
	defer os.RemoveAll(dir)
	args := []string{"verify", "-purpose", "sslserver"}
	if v.authLevelOption {
		args = append(args, "-auth_level", "0")
	}
	if len(v.caPEM) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "roots.pem"), v.caPEM, 0600); err != nil {
			return err
		}
		args = append(args, "-trusted", "roots.pem")
		if v.partialChainOption {
			args = append(args, "-partial_chain")
		}
	}
	var chain bytes.Buffer
	for i, cert := range peers {
		// Only SHA-1 is added to the usual signature algorithms. In particular,
		// the presence of an extra SHA-1 certificate must not enable MD5.
		switch cert.SignatureAlgorithm {
		case x509.MD2WithRSA, x509.MD5WithRSA, x509.DSAWithSHA1, x509.DSAWithSHA256, x509.UnknownSignatureAlgorithm:
			return errors.New("域控证书签名算法不受支持")
		}
		block := &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}
		if i == 0 {
			if err := os.WriteFile(filepath.Join(dir, "peer.pem"), pem.EncodeToMemory(block), 0600); err != nil {
				return err
			}
		} else {
			_ = pem.Encode(&chain, block)
		}
	}
	if chain.Len() > 0 {
		if err := os.WriteFile(filepath.Join(dir, "chain.pem"), chain.Bytes(), 0600); err != nil {
			return err
		}
		args = append(args, "-untrusted", "chain.pem")
	}
	cmd := exec.CommandContext(ctx, v.openssl, append(args, "peer.pem")...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	// Some older verify commands report certificate warnings and still exit 0.
	// Require a clean result for the exact leaf presented on this connection.
	if err != nil || strings.TrimSpace(string(output)) != "peer.pem: OK" {
		return errLegacyDirectoryChain
	}
	return nil
}
