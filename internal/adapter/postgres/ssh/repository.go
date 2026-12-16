package ssh

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
)

const (
	hostColumns  = `id, owner_user_id, name, host, port, username, secret_encrypted, sort_order, created_at, updated_at`
	knownColumns = `id, owner_user_id, host, port, key_type, fingerprint, created_at`
)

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
	if r == nil || r.cipher == nil {
		return domainssh.ErrEncryptionUnavailable
	}
	if r.db == nil {
		return domainssh.ErrProfileUnavailable
	}
	return nil
}

func (r *Repository) ListHosts(ctx context.Context, owner int64) ([]domainssh.Host, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+hostColumns+`
FROM ssh_hosts
WHERE owner_user_id = $1
ORDER BY sort_order, id
`, owner)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainssh.Host{}
	for rows.Next() {
		host, _, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, host)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) Host(ctx context.Context, owner int64, id int64) (domainssh.Host, error) {
	host, _, err := r.host(ctx, owner, id)
	return host, err
}

func (r *Repository) Target(ctx context.Context, owner int64, id int64) (sshclient.Target, domainssh.Host, error) {
	host, secret, err := r.host(ctx, owner, id)
	if err != nil {
		return sshclient.Target{}, domainssh.Host{}, err
	}
	if len(secret) == 0 {
		return sshclient.Target{}, domainssh.Host{}, domainssh.ErrPasswordMissing
	}
	plaintext, err := r.cipher.Open(secret)
	if err != nil {
		return sshclient.Target{}, domainssh.Host{}, domainssh.ErrPasswordUndecryptable
	}
	return sshclient.Target{
		Host:     host.Host,
		Port:     host.Port,
		Username: host.Username,
		Password: string(plaintext),
	}, host, nil
}

func (r *Repository) InsertHost(ctx context.Context, host domainssh.Host) (domainssh.Host, error) {
	if err := r.ready(); err != nil {
		return domainssh.Host{}, err
	}
	secret, err := r.seal(host.Password)
	if err != nil {
		return domainssh.Host{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO ssh_hosts (owner_user_id, name, host, port, username, secret_encrypted, sort_order)
VALUES ($1, $2, $3, $4, $5, $6, COALESCE(
    (SELECT MAX(sort_order) + 1 FROM ssh_hosts WHERE owner_user_id = $1), 0))
RETURNING `+hostColumns, host.OwnerID, host.Name, host.Host, host.Port, host.Username, secret)
	stored, _, err := scanHost(row)
	return stored, err
}

func (r *Repository) UpdateHost(ctx context.Context, owner int64, id int64, host domainssh.Host) (domainssh.Host, error) {
	if err := r.ready(); err != nil {
		return domainssh.Host{}, err
	}
	secret, err := r.seal(host.Password)
	if err != nil {
		return domainssh.Host{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE ssh_hosts
SET name = $3,
    host = $4,
    port = $5,
    username = $6,
    secret_encrypted = COALESCE($7, secret_encrypted)
WHERE owner_user_id = $1 AND id = $2
RETURNING `+hostColumns, owner, id, host.Name, host.Host, host.Port, host.Username, secret)
	stored, _, err := scanHost(row)
	return stored, err
}

func (r *Repository) DeleteHost(ctx context.Context, owner int64, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM ssh_hosts WHERE owner_user_id = $1 AND id = $2`, owner, id)
	if err != nil {
		return domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) ListKnownHosts(ctx context.Context, owner int64) ([]domainssh.KnownHost, error) {
	if r == nil || r.db == nil {
		return nil, domain.ErrUnavailable
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+knownColumns+` FROM ssh_known_hosts WHERE owner_user_id = $1 ORDER BY host, port`, owner)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainssh.KnownHost{}
	for rows.Next() {
		item, err := scanKnownHost(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) DeleteKnownHost(ctx context.Context, owner int64, id int64) error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM ssh_known_hosts WHERE id = $1 AND owner_user_id = $2`, id, owner)
	if err != nil {
		return domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) GetKnownHost(ctx context.Context, owner int64, host string, port int) (sshclient.KnownHost, error) {
	if r == nil || r.db == nil {
		return sshclient.KnownHost{}, sshclient.ErrKnownHostNotFound
	}
	row := r.db.QueryRowContext(ctx,
		`SELECT `+knownColumns+` FROM ssh_known_hosts WHERE owner_user_id = $1 AND host = $2 AND port = $3`,
		owner, host, port)
	item, err := scanKnownHost(row)
	if errors.Is(err, domain.ErrNotFound) {
		return sshclient.KnownHost{}, sshclient.ErrKnownHostNotFound
	}
	if err != nil {
		return sshclient.KnownHost{}, err
	}
	return knownHost(item), nil
}

func (r *Repository) PinKnownHost(ctx context.Context, record sshclient.KnownHost) (sshclient.KnownHost, error) {
	if r == nil || r.db == nil {
		return sshclient.KnownHost{}, domain.ErrUnavailable
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO ssh_known_hosts (owner_user_id, host, port, key_type, fingerprint)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+knownColumns, record.OwnerID, record.Host, record.Port, record.KeyType, record.Fingerprint)
	item, err := scanKnownHost(row)
	if err != nil {
		if errors.Is(err, domain.ErrAlreadyExists) {
			return sshclient.KnownHost{}, sshclient.ErrKnownHostExists
		}
		return sshclient.KnownHost{}, err
	}
	return knownHost(item), nil
}

func (r *Repository) host(ctx context.Context, owner int64, id int64) (domainssh.Host, []byte, error) {
	if err := r.ready(); err != nil {
		return domainssh.Host{}, nil, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+hostColumns+`
FROM ssh_hosts
WHERE owner_user_id = $1 AND id = $2
`, owner, id)
	return scanHost(row)
}

func (r *Repository) seal(password *string) (any, error) {
	if password == nil {
		return nil, nil
	}
	sealed, err := r.cipher.Seal([]byte(*password))
	if err != nil {
		return nil, domain.Internal(err)
	}
	return sealed, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanHost(source scanner) (domainssh.Host, []byte, error) {
	var host domainssh.Host
	var secret []byte
	err := source.Scan(&host.ID, &host.OwnerID, &host.Name, &host.Host, &host.Port, &host.Username,
		&secret, &host.SortOrder, &host.CreatedAt, &host.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainssh.Host{}, nil, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainssh.Host{}, nil, domain.ErrAlreadyExists
		}
		return domainssh.Host{}, nil, domain.Internal(err)
	}
	host.HasSecret = len(secret) > 0
	return host, secret, nil
}

func scanKnownHost(source scanner) (domainssh.KnownHost, error) {
	var item domainssh.KnownHost
	err := source.Scan(&item.ID, &item.OwnerID, &item.Host, &item.Port, &item.KeyType, &item.Fingerprint,
		&item.CreatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainssh.KnownHost{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainssh.KnownHost{}, domain.ErrAlreadyExists
		}
		return domainssh.KnownHost{}, domain.Internal(err)
	}
	return item, nil
}

func knownHost(item domainssh.KnownHost) sshclient.KnownHost {
	return sshclient.KnownHost{
		ID:          item.ID,
		OwnerID:     item.OwnerID,
		Host:        item.Host,
		Port:        item.Port,
		KeyType:     item.KeyType,
		Fingerprint: item.Fingerprint,
	}
}

func nullInt64(value int64) sql.NullInt64 {
	if value == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: value, Valid: true}
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domainssh.ErrProfileUnavailable
	}
	return nil
}
