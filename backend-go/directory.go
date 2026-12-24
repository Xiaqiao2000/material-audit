package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-ldap/ldap/v3"
)

type directoryIdentity struct {
	Username    string
	DisplayName string
}

type directoryClient struct {
	address        string
	baseDN         string
	scope          *ldap.DN
	bindFormat     string
	startTLS       bool
	tlsConfig      *tls.Config
	legacyVerifier *directoryLegacyVerifier
}

var (
	directoryShortName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	errDirectoryDenied = errors.New("域账号或密码无效")
)

const directoryTimeout = 8 * time.Second

// checkDirectoryTLS follows the same transport path as a login and closes the
// verified connection before any bind or directory search.
func checkDirectoryTLS(ctx context.Context) error {
	if os.Getenv("AUDIT_AUTH_MODE") != "ad" {
		return errors.New("域控预检需要 AUDIT_AUTH_MODE=ad")
	}
	d, err := loadDirectoryConfig()
	if err != nil {
		return err
	}
	if d == nil {
		return errors.New("域控预检需要 LDAP 连接配置")
	}
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	_, closeConn, err := d.connect(ctx)
	if err != nil {
		return err
	}
	closeConn()
	return nil
}

func loadDirectoryConfig() (*directoryClient, error) {
	rawURL := strings.TrimSpace(os.Getenv("LDAP_URL"))
	base := strings.TrimSpace(os.Getenv("LDAP_BASE_DN"))
	format := strings.TrimSpace(os.Getenv("LDAP_BIND_FORMAT"))
	start := strings.TrimSpace(os.Getenv("LDAP_START_TLS"))
	caFile := strings.TrimSpace(os.Getenv("LDAP_CA_FILE"))
	allowLegacy, err := directoryLegacyEnabled()
	if err != nil {
		return nil, err
	}
	if rawURL == "" && base == "" && format == "" && start == "" && caFile == "" && !allowLegacy {
		return nil, nil
	}

	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("LDAP_URL 必须为域控主机地址")
	}
	startTLS := false
	if start != "" {
		startTLS, err = strconv.ParseBool(start)
		if err != nil {
			return nil, errors.New("LDAP_START_TLS 必须为布尔值")
		}
	}
	if !((u.Scheme == "ldaps" && !startTLS) || (u.Scheme == "ldap" && startTLS)) {
		return nil, errors.New("使用 ldaps，或使用 ldap 并开启 LDAP_START_TLS")
	}
	port := u.Port()
	if port == "" {
		port = "636"
		if startTLS {
			port = "389"
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, errors.New("LDAP_URL 端口无效")
	}
	scope, err := ldap.ParseDN(base)
	if err != nil || len(scope.RDNs) == 0 {
		return nil, errors.New("LDAP_BASE_DN 必须为有效的非空 DN")
	}
	if strings.Count(format, "{username}") != 1 || strings.ContainsAny(strings.ReplaceAll(format, "{username}", ""), "{}\r\n\x00") {
		return nil, errors.New("LDAP_BIND_FORMAT 必须恰好包含一个 {username}")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
	var certs []byte
	if caFile != "" {
		certs, err = os.ReadFile(caFile)
		if err != nil {
			return nil, errors.New("无法读取 LDAP_CA_FILE")
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(certs) {
			return nil, errors.New("LDAP_CA_FILE 中未找到可信 PEM 证书")
		}
	}
	var verifier *directoryLegacyVerifier
	if allowLegacy {
		verifier, err = newDirectoryLegacyVerifier(certs)
		if err != nil {
			return nil, err
		}
	}
	return &directoryClient{
		address:        net.JoinHostPort(u.Hostname(), port),
		baseDN:         base,
		scope:          scope,
		bindFormat:     format,
		startTLS:       startTLS,
		tlsConfig:      cfg,
		legacyVerifier: verifier,
	}, nil
}

// connect returns a TLS-verified LDAP connection. The shared deadline also
// bounds StartTLS handshakes and reads inside the LDAP library.
func (d *directoryClient) connect(ctx context.Context) (*ldap.Conn, func(), error) {
	var dialer net.Dialer
	raw, err := dialer.DialContext(ctx, "tcp", d.address)
	if err != nil {
		var dns *net.DNSError
		if errors.As(err, &dns) {
			return nil, nil, errors.New("域控 DNS 解析失败")
		}
		return nil, nil, errors.New("域控连接失败")
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	closeSocket := func() { stop(); _ = raw.Close() }
	deadline, _ := ctx.Deadline()
	if err = raw.SetDeadline(deadline); err != nil {
		closeSocket()
		return nil, nil, errors.New("设置域控连接超时失败")
	}
	var socket net.Conn = raw
	cfg := d.tlsConfig
	if d.legacyVerifier != nil {
		cfg = d.legacyVerifier.forConnection(ctx, cfg)
	}
	if !d.startTLS {
		encrypted := tls.Client(raw, cfg)
		if err = encrypted.HandshakeContext(ctx); err != nil {
			closeSocket()
			if hint := d.legacyTLSError(err); hint != nil {
				return nil, nil, hint
			}
			var authority x509.UnknownAuthorityError
			var host x509.HostnameError
			var invalid x509.CertificateInvalidError
			switch {
			case errors.As(err, &authority):
				return nil, nil, errors.New("域控 TLS 证书签发链不受信任")
			case errors.As(err, &host):
				return nil, nil, errors.New("域控 TLS 证书主机名不匹配")
			case errors.As(err, &invalid):
				return nil, nil, errors.New("域控 TLS 证书无效，请检查有效期和证书用途")
			default:
				return nil, nil, errors.New("域控 TLS 握手失败")
			}
		}
		socket = encrypted
	}
	conn := ldap.NewConn(socket, !d.startTLS)
	conn.SetTimeout(directoryTimeout)
	conn.Start()
	closeConn := func() { stop(); _ = conn.Close() }
	if d.startTLS {
		if err = conn.StartTLS(cfg); err != nil {
			closeConn()
			if hint := d.legacyTLSError(err); hint != nil {
				return nil, nil, hint
			}
			return nil, nil, errors.New("域控 StartTLS 失败")
		}
	}
	return conn, closeConn, nil
}

func (d *directoryClient) Authenticate(ctx context.Context, username, password string) (directoryIdentity, error) {
	if !directoryShortName.MatchString(username) || password == "" {
		return directoryIdentity{}, errDirectoryDenied
	}
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	conn, closeConn, err := d.connect(ctx)
	if err != nil {
		return directoryIdentity{}, err
	}
	defer closeConn()
	if err = conn.Bind(strings.Replace(d.bindFormat, "{username}", username, 1), password); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return directoryIdentity{}, errDirectoryDenied
		}
		return directoryIdentity{}, errors.New("域控绑定服务异常")
	}
	filter := "(&(objectClass=user)(sAMAccountName=" + ldap.EscapeFilter(username) + "))"
	query := ldap.NewSearchRequest(d.baseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		2, int(directoryTimeout/time.Second), false, filter, []string{"sAMAccountName", "displayName"}, nil)
	query.EnforceSizeLimit = true
	result, err := conn.Search(query)
	if ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) || errors.Is(err, ldap.ErrSizeLimitExceeded) {
		return directoryIdentity{}, errDirectoryDenied
	}
	if err != nil {
		return directoryIdentity{}, errors.New("域控身份查询失败")
	}
	// Search completed on the bound server. Only its entries establish identity;
	// continuation references are never contacted.
	if len(result.Entries) != 1 {
		return directoryIdentity{}, errDirectoryDenied
	}
	entry := result.Entries[0]
	entryDN, err := ldap.ParseDN(entry.DN)
	if err != nil || !(d.scope.EqualFold(entryDN) || d.scope.AncestorOfFold(entryDN)) {
		return directoryIdentity{}, errDirectoryDenied
	}
	accounts := entry.GetEqualFoldAttributeValues("sAMAccountName")
	if len(accounts) != 1 || !directoryShortName.MatchString(accounts[0]) || !strings.EqualFold(accounts[0], username) {
		return directoryIdentity{}, errDirectoryDenied
	}
	name := strings.TrimSpace(entry.GetEqualFoldAttributeValue("displayName"))
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 150 {
		name = accounts[0]
	}
	return directoryIdentity{Username: accounts[0], DisplayName: name}, nil
}
