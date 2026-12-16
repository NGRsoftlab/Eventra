package ldap

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainldap "epsgen/internal/domain/ldap"
)

const settingsColumns = `enabled, domain, servers, bind_dn, bind_password_encrypted, user_base,
    username_attribute, tls, insecure_skip_verify, connect_timeout_seconds,
    COALESCE(updated_by_user_id, 0), updated_by_username, updated_at`

type Cipher interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

type Repository struct {
	db     *sql.DB
	cipher Cipher
}

func NewRepository(db *sql.DB, cipher Cipher) *Repository {
	return &Repository{db: db, cipher: cipher}
}

func (r *Repository) Ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	if r.cipher == nil {
		return domainldap.ErrEncryptionUnavailable
	}
	return nil
}

func (r *Repository) Load(ctx context.Context) (domainldap.Settings, error) {
	if err := r.Ready(); err != nil {
		return domainldap.Settings{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+settingsColumns+`
FROM ldap_settings
WHERE id = 1`)
	return r.scan(row)
}

func (r *Repository) Save(ctx context.Context, settings domainldap.Settings) (domainldap.Settings, error) {
	if err := r.Ready(); err != nil {
		return domainldap.Settings{}, err
	}
	var sealed []byte
	if settings.BindPassword != "" {
		encrypted, err := r.cipher.Seal([]byte(settings.BindPassword))
		if err != nil {
			return domainldap.Settings{}, domain.Internal(err)
		}
		sealed = encrypted
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO ldap_settings (id, enabled, domain, servers, bind_dn, bind_password_encrypted, user_base,
    username_attribute, tls, insecure_skip_verify, connect_timeout_seconds,
    updated_by_user_id, updated_by_username)
VALUES (1, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (id) DO UPDATE
SET enabled = EXCLUDED.enabled,
    domain = EXCLUDED.domain,
    servers = EXCLUDED.servers,
    bind_dn = EXCLUDED.bind_dn,
    bind_password_encrypted = COALESCE(EXCLUDED.bind_password_encrypted, ldap_settings.bind_password_encrypted),
    user_base = EXCLUDED.user_base,
    username_attribute = EXCLUDED.username_attribute,
    tls = EXCLUDED.tls,
    insecure_skip_verify = EXCLUDED.insecure_skip_verify,
    connect_timeout_seconds = EXCLUDED.connect_timeout_seconds,
    updated_by_user_id = EXCLUDED.updated_by_user_id,
    updated_by_username = EXCLUDED.updated_by_username
RETURNING `+settingsColumns,
		settings.Enabled, settings.Domain, pq.Array(serverAddresses(settings.Servers)), settings.BindDN,
		sealed, settings.UserBase, settings.UsernameAttribute, string(settings.TLS),
		settings.InsecureSkipVerify, int64(settings.ConnectTimeout/time.Second),
		nullInt64(settings.UpdatedByUserID), settings.UpdatedBy)
	return r.scan(row)
}

func (r *Repository) scan(row *sql.Row) (domainldap.Settings, error) {
	var (
		settings       domainldap.Settings
		servers        pq.StringArray
		sealed         []byte
		tlsMode        string
		timeoutSeconds int64
		updatedAt      time.Time
	)
	err := row.Scan(&settings.Enabled, &settings.Domain, &servers, &settings.BindDN, &sealed,
		&settings.UserBase, &settings.UsernameAttribute, &tlsMode, &settings.InsecureSkipVerify,
		&timeoutSeconds, &settings.UpdatedByUserID, &settings.UpdatedBy, &updatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainldap.Settings{}, domain.ErrNotFound
	case err != nil:
		return domainldap.Settings{}, domain.Internal(err)
	}

	settings.TLS = domainldap.TLSMode(tlsMode)
	settings.ConnectTimeout = time.Duration(timeoutSeconds) * time.Second
	settings.UpdatedAt = updatedAt.UTC()
	settings.Servers = parseServers(servers, settings.DefaultPort())

	if len(sealed) > 0 {
		plaintext, err := r.cipher.Open(sealed)
		if err != nil {
			log.Printf("epsgen: WARNING stored LDAP bind password cannot be decrypted with the current key, save it again: %v", err)
		} else {
			settings.BindPassword = string(plaintext)
			settings.HasBindPassword = true
		}
	}
	return settings, nil
}

func parseServers(raw []string, defaultPort int) []domainldap.Server {
	servers := make([]domainldap.Server, 0, len(raw))
	for _, item := range raw {
		server, err := domainldap.ParseServer(item, defaultPort)
		if err != nil {
			log.Printf("epsgen: WARNING stored LDAP server address %q is invalid: %v", item, err)
			continue
		}
		servers = append(servers, server)
	}
	return servers
}

func serverAddresses(servers []domainldap.Server) []string {
	addresses := make([]string, 0, len(servers))
	for _, server := range servers {
		addresses = append(addresses, server.Address())
	}
	return addresses
}

func nullInt64(value int64) sql.NullInt64 {
	if value == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: value, Valid: true}
}
