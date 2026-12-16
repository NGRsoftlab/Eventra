package ldap

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	goldap "github.com/go-ldap/ldap/v3"

	"epsgen/internal/domain"
	domainldap "epsgen/internal/domain/ldap"
)

const (
	searchTimeLimit  = 10
	probeSampleLimit = 5
)

type Directory struct{}

func NewDirectory() *Directory {
	return &Directory{}
}

func (d *Directory) Authenticate(ctx context.Context, settings domainldap.Settings,
	username string, password string) error {
	username = strings.TrimSpace(username)
	if password == "" {
		return domainldap.ErrEmptyPassword
	}
	if username == "" {
		return domainldap.ErrUserNotFound
	}
	if !settings.Configured() {
		return domainldap.ErrNotConfigured
	}

	conn, _, err := dial(ctx, settings)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	if err := conn.Bind(settings.BindDN, settings.BindPassword); err != nil {
		log.Printf("ldap: service bind failed dn=%q: %v", settings.BindDN, err)
		return domain.Wrap(err, domainldap.ErrBindDenied.Kind, domainldap.ErrBindDenied.Code,
			domainldap.ErrBindDenied.Message)
	}

	userDN, err := findUser(conn, settings, username)
	if err != nil {
		return err
	}

	if err := conn.Bind(userDN, password); err != nil {
		if goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials) {
			return domainldap.ErrInvalidCredentials
		}
		log.Printf("ldap: user bind failed dn=%q: %v", userDN, err)
		return domain.Wrap(err, domainldap.ErrInvalidCredentials.Kind, domainldap.ErrInvalidCredentials.Code,
			domainldap.ErrInvalidCredentials.Message)
	}
	return nil
}

func (d *Directory) Probe(ctx context.Context, settings domainldap.Settings) (domainldap.ProbeResult, error) {
	if len(settings.Servers) == 0 || settings.UserBase == "" {
		return domainldap.ProbeResult{}, domainldap.ErrNotConfigured
	}
	started := time.Now()

	conn, server, err := dial(ctx, settings)
	if err != nil {
		return domainldap.ProbeResult{}, err
	}
	defer func() { _ = conn.Close() }()

	if err := conn.Bind(settings.BindDN, settings.BindPassword); err != nil {
		log.Printf("ldap: probe bind failed dn=%q: %v", settings.BindDN, err)
		return domainldap.ProbeResult{}, domain.Wrap(err, domainldap.ErrBindDenied.Kind,
			domainldap.ErrBindDenied.Code, domainldap.ErrBindDenied.Message)
	}

	request := goldap.NewSearchRequest(settings.UserBase, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases,
		probeSampleLimit, searchTimeLimit, false,
		fmt.Sprintf("(%s=*)", settings.UsernameAttribute), []string{"dn"}, nil)
	result, err := conn.Search(request)
	switch {
	case goldap.IsErrorWithCode(err, goldap.LDAPResultSizeLimitExceeded):
	case err != nil:
		return domainldap.ProbeResult{}, searchError(settings, err)
	}
	entries := 0
	if result != nil {
		entries = len(result.Entries)
	}
	return domainldap.ProbeResult{
		Server:  server.Address(),
		Entries: entries,
		Elapsed: time.Since(started),
	}, nil
}

func dial(ctx context.Context, settings domainldap.Settings) (*goldap.Conn, domainldap.Server, error) {
	for _, server := range settings.Servers {
		if err := ctx.Err(); err != nil {
			return nil, domainldap.Server{}, domain.Wrap(err, domainldap.ErrUnreachable.Kind,
				domainldap.ErrUnreachable.Code, domainldap.ErrUnreachable.Message)
		}
		conn, err := connect(settings, server)
		if err != nil {
			log.Printf("ldap: server %s is unreachable: %v", server, err)
			continue
		}
		return conn, server, nil
	}
	return nil, domainldap.Server{}, domainldap.ErrUnreachable
}

func connect(settings domainldap.Settings, server domainldap.Server) (*goldap.Conn, error) {
	scheme := "ldap"
	if settings.TLS == domainldap.TLSLDAPS {
		scheme = "ldaps"
	}
	conn, err := goldap.DialURL(scheme+"://"+server.Address(),
		goldap.DialWithDialer(&net.Dialer{Timeout: settings.ConnectTimeout}),
		goldap.DialWithTLSConfig(tlsConfig(settings, server)))
	if err != nil {
		return nil, err
	}
	conn.SetTimeout(settings.ConnectTimeout)
	if settings.TLS == domainldap.TLSStartTLS {
		if err := conn.StartTLS(tlsConfig(settings, server)); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func tlsConfig(settings domainldap.Settings, server domainldap.Server) *tls.Config {
	return &tls.Config{
		ServerName:         server.Host,
		InsecureSkipVerify: settings.InsecureSkipVerify,
		MinVersion:         tls.VersionTLS12,
	}
}

func findUser(conn *goldap.Conn, settings domainldap.Settings, username string) (string, error) {
	request := goldap.NewSearchRequest(settings.UserBase, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases,
		2, searchTimeLimit, false, userFilter(settings, username), []string{"dn"}, nil)
	result, err := conn.Search(request)
	switch {
	case goldap.IsErrorWithCode(err, goldap.LDAPResultSizeLimitExceeded):
		return "", domainldap.ErrAmbiguousUser
	case err != nil:
		return "", searchError(settings, err)
	}
	switch {
	case len(result.Entries) == 0:
		return "", domainldap.ErrUserNotFound
	case len(result.Entries) > 1:
		return "", domainldap.ErrAmbiguousUser
	}
	userDN := strings.TrimSpace(result.Entries[0].DN)
	if userDN == "" {
		return "", domainldap.ErrUserNotFound
	}
	return userDN, nil
}

func userFilter(settings domainldap.Settings, username string) string {
	login := goldap.EscapeFilter(username)
	clauses := []string{fmt.Sprintf("(%s=%s)", settings.UsernameAttribute, login)}
	if !strings.EqualFold(settings.UsernameAttribute, "userPrincipalName") {
		clauses = append(clauses, fmt.Sprintf("(userPrincipalName=%s)", login))
		if principal := settings.UserPrincipal(username); principal != username {
			clauses = append(clauses, fmt.Sprintf("(userPrincipalName=%s)", goldap.EscapeFilter(principal)))
		}
	}
	if len(clauses) == 1 {
		return clauses[0]
	}
	return "(|" + strings.Join(clauses, "") + ")"
}

func searchError(settings domainldap.Settings, err error) error {
	log.Printf("ldap: search failed base=%q attribute=%q: %v", settings.UserBase, settings.UsernameAttribute, err)
	return domain.Wrap(err, domain.KindUpstream, "ldap_search_failed", "каталог не выполнил поиск пользователя")
}
