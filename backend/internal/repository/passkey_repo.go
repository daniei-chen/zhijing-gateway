package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/daniei-chen/zhijing-gateway/internal/service"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/lib/pq"
)

type passkeyRepository struct {
	db *sql.DB
}

func NewPasskeyRepository(db *sql.DB) service.PasskeyRepository {
	return &passkeyRepository{db: db}
}

func (r *passkeyRepository) EnsureUserHandle(
	ctx context.Context,
	userID int64,
	candidate []byte,
) ([]byte, error) {
	if len(candidate) < 16 || len(candidate) > 64 {
		return nil, fmt.Errorf("passkey user handle must contain 16-64 bytes")
	}
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO passkey_user_handles (user_id, user_handle)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO NOTHING
	`, userID, candidate); err != nil {
		return nil, fmt.Errorf("ensure passkey user handle: %w", err)
	}
	return r.GetUserHandle(ctx, userID)
}

func (r *passkeyRepository) GetUserHandle(ctx context.Context, userID int64) ([]byte, error) {
	var handle []byte
	err := r.db.QueryRowContext(ctx, `
		SELECT user_handle
		FROM passkey_user_handles
		WHERE user_id = $1
	`, userID).Scan(&handle)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPasskeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get passkey user handle: %w", err)
	}
	return handle, nil
}

func (r *passkeyRepository) GetByCredentialID(
	ctx context.Context,
	credentialID []byte,
) (*service.PasskeyCredentialRecord, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT c.id, c.user_id, h.user_handle, c.name, c.credential_data,
		       c.last_used_at, c.created_at, c.updated_at
		FROM passkey_credentials c
		JOIN passkey_user_handles h ON h.user_id = c.user_id
		WHERE c.credential_id = $1
	`, credentialID)
	record, err := scanPasskeyCredential(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPasskeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get passkey credential: %w", err)
	}
	return record, nil
}

func (r *passkeyRepository) ListByUserID(
	ctx context.Context,
	userID int64,
) ([]service.PasskeyCredentialRecord, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.id, c.user_id, h.user_handle, c.name, c.credential_data,
		       c.last_used_at, c.created_at, c.updated_at
		FROM passkey_credentials c
		JOIN passkey_user_handles h ON h.user_id = c.user_id
		WHERE c.user_id = $1
		ORDER BY c.created_at DESC, c.id DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list passkey credentials: %w", err)
	}
	defer func() { _ = rows.Close() }()

	records := make([]service.PasskeyCredentialRecord, 0)
	for rows.Next() {
		record, scanErr := scanPasskeyCredential(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan passkey credential: %w", scanErr)
		}
		records = append(records, *record)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("list passkey credentials: %w", err)
	}
	return records, nil
}

func (r *passkeyRepository) Create(
	ctx context.Context,
	record *service.PasskeyCredentialRecord,
) (*service.PasskeyCredentialRecord, error) {
	if record == nil || len(record.Credential.ID) == 0 {
		return nil, fmt.Errorf("passkey credential is required")
	}
	credentialJSON, err := json.Marshal(record.Credential)
	if err != nil {
		return nil, fmt.Errorf("encode passkey credential: %w", err)
	}
	name := strings.TrimSpace(record.Name)
	if name == "" {
		name = "Passkey"
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin passkey enrollment: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := requirePasskeyMode(ctx, tx, record.UserID, record.ExpectedPasskeyRequired); err != nil {
		return nil, err
	}

	created := &service.PasskeyCredentialRecord{
		UserID:     record.UserID,
		UserHandle: append([]byte(nil), record.UserHandle...),
		Name:       name,
		Credential: record.Credential,
	}
	err = tx.QueryRowContext(ctx, `
		INSERT INTO passkey_credentials
		    (user_id, credential_id, name, credential_data)
		VALUES ($1, $2, $3, $4::jsonb)
		RETURNING id, name, created_at, updated_at
	`, record.UserID, record.Credential.ID, name, string(credentialJSON)).
		Scan(&created.ID, &created.Name, &created.CreatedAt, &created.UpdatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return nil, service.ErrPasskeyExists
		}
		return nil, fmt.Errorf("create passkey credential: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit passkey enrollment: %w", err)
	}
	return created, nil
}

func (r *passkeyRepository) UpdateCredential(
	ctx context.Context,
	userID int64,
	credential *webauthn.Credential,
	usedAt time.Time,
) error {
	if credential == nil || len(credential.ID) == 0 {
		return fmt.Errorf("passkey credential is required")
	}
	credentialJSON, err := json.Marshal(credential)
	if err != nil {
		return fmt.Errorf("encode passkey credential: %w", err)
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE passkey_credentials
		SET credential_data = $3::jsonb, last_used_at = $4, updated_at = NOW()
		WHERE user_id = $1 AND credential_id = $2
	`, userID, credential.ID, string(credentialJSON), usedAt.UTC())
	if err != nil {
		return fmt.Errorf("update passkey credential: %w", err)
	}
	return requirePasskeyAffected(result)
}

func (r *passkeyRepository) Rename(
	ctx context.Context,
	userID, credentialID int64,
	name string,
) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE passkey_credentials
		SET name = $3, updated_at = NOW()
		WHERE user_id = $1 AND id = $2
	`, userID, credentialID, name)
	if err != nil {
		return fmt.Errorf("rename passkey credential: %w", err)
	}
	return requirePasskeyAffected(result)
}

func (r *passkeyRepository) Delete(
	ctx context.Context,
	userID, credentialID int64,
	expectedPasskeyRequired bool,
) error {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("begin passkey deletion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := requirePasskeyMode(ctx, tx, userID, expectedPasskeyRequired); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		DELETE FROM passkey_credentials
		WHERE user_id = $1 AND id = $2
	`, userID, credentialID)
	if err != nil {
		return fmt.Errorf("delete passkey credential: %w", err)
	}
	if err := requirePasskeyAffected(result); err != nil {
		return err
	}
	if expectedPasskeyRequired {
		var hasRemaining bool
		err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM passkey_credentials WHERE user_id = $1)
		`, userID).Scan(&hasRemaining)
		if err != nil {
			return fmt.Errorf("check remaining passkeys: %w", err)
		}
		if !hasRemaining {
			return service.ErrPasskeyLastRequired
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit passkey deletion: %w", err)
	}
	return nil
}

func (r *passkeyRepository) MigrateTotp(
	ctx context.Context,
	userID int64,
	expectedEncryptedTOTP string,
	credentialID []byte,
) error {
	if expectedEncryptedTOTP == "" || len(credentialID) == 0 {
		return service.ErrPasskeyVerify
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("begin TOTP retirement: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	required, err := lockPasskeyUser(ctx, tx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPasskeyVerify
	}
	if err != nil {
		return err
	}
	if required {
		return service.ErrPasskeyVerify
	}
	// In READ COMMITTED this statement sees credential changes committed before
	// we acquired the user lock. Delete cannot remove the credential while held.
	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET passkey_required = TRUE, totp_enabled = FALSE,
		    totp_secret_encrypted = NULL, totp_enabled_at = NULL,
		    token_version = token_version + 1, updated_at = NOW()
		WHERE id = $1 AND totp_enabled AND totp_secret_encrypted = $2 AND status = $4
		  AND EXISTS (
		      SELECT 1 FROM passkey_credentials WHERE user_id = $1 AND credential_id = $3
		  )
	`, userID, expectedEncryptedTOTP, credentialID, service.StatusActive)
	if err != nil {
		return fmt.Errorf("retire TOTP: %w", err)
	}
	if err := requirePasskeyAffected(result); err != nil {
		if errors.Is(err, service.ErrPasskeyNotFound) {
			return service.ErrPasskeyVerify
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit TOTP retirement: %w", err)
	}
	return nil
}

// A single user row lock serializes retirement and credential writes affecting
// which credentials the account can use to sign in.
func lockPasskeyUser(ctx context.Context, tx *sql.Tx, userID int64) (bool, error) {
	var required bool
	err := tx.QueryRowContext(ctx, `
		SELECT passkey_required FROM users
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, userID).Scan(&required)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("lock passkey user: %w", err)
	}
	return required, err
}

func requirePasskeyMode(ctx context.Context, tx *sql.Tx, userID int64, expectedRequired bool) error {
	required, err := lockPasskeyUser(ctx, tx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPasskeyNotFound
	}
	if err != nil {
		return err
	}
	if required != expectedRequired {
		return service.ErrPasskeyManagementProof
	}
	return nil
}

type passkeyScanner interface {
	Scan(dest ...any) error
}

func scanPasskeyCredential(scanner passkeyScanner) (*service.PasskeyCredentialRecord, error) {
	var (
		record         service.PasskeyCredentialRecord
		credentialJSON []byte
	)
	if err := scanner.Scan(
		&record.ID,
		&record.UserID,
		&record.UserHandle,
		&record.Name,
		&credentialJSON,
		&record.LastUsedAt,
		&record.CreatedAt,
		&record.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(credentialJSON, &record.Credential); err != nil {
		return nil, fmt.Errorf("decode passkey credential: %w", err)
	}
	return &record, nil
}

func requirePasskeyAffected(result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrPasskeyNotFound
	}
	return nil
}
