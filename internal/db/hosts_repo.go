package db

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Host struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Hostname        string     `json:"hostname"`
	Port            int        `json:"port"`
	Username        string     `json:"username"`
	KeyID           *string    `json:"key_id"`
	JumpHostID      *string    `json:"jump_host_id"`
	EnvTag          string     `json:"env_tag"`
	TabColor        string     `json:"tab_color"`
	IsTemporary     bool       `json:"is_temporary"`
	CountryCode     string     `json:"country_code"`
	CountryLocked   bool       `json:"country_locked"`
	LastConnectedAt *time.Time `json:"last_connected_at" ts_type:"string"`
	CreatedAt       time.Time  `json:"created_at" ts_type:"string"`
}

type HostsRepo struct {
	db *sql.DB
}

// При обычном редактировании метаданных сохраняем актуальный флаг из БД.
// Вставка всегда принимает страну из h; при обновлении её меняют только явно.
func (r *HostsRepo) Upsert(ctx context.Context, h *Host, updateCountry bool) error {
	if h.ID == "" {
		h.ID = uuid.NewString()
	}
	if h.Port == 0 {
		h.Port = 22
	}
	if h.EnvTag == "" {
		h.EnvTag = "dev"
	}

	result, err := r.db.ExecContext(ctx, `
		INSERT INTO hosts (id, name, hostname, port, username, key_id, jump_host_id, env_tag, tab_color, is_temporary, country_code, country_locked)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM host_groups WHERE name = ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			hostname = excluded.hostname,
			port = excluded.port,
			username = excluded.username,
			key_id = excluded.key_id,
			jump_host_id = excluded.jump_host_id,
			env_tag = excluded.env_tag,
			tab_color = excluded.tab_color,
			is_temporary = excluded.is_temporary,
			country_code = CASE
				WHEN ? THEN excluded.country_code
				WHEN hosts.hostname <> excluded.hostname AND hosts.country_locked = 0 THEN ''
				ELSE hosts.country_code END,
			country_locked = CASE WHEN ? THEN excluded.country_locked ELSE hosts.country_locked END`,
		h.ID, h.Name, h.Hostname, h.Port, h.Username, h.KeyID, h.JumpHostID, h.EnvTag, h.TabColor, boolToInt(h.IsTemporary),
		h.CountryCode, boolToInt(h.CountryLocked), h.EnvTag, updateCountry, updateCountry,
	)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrGroupNotFound
	}
	return err
}

func (r *HostsRepo) List(ctx context.Context) ([]Host, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, hostname, port, username, key_id, jump_host_id, env_tag, tab_color, is_temporary, country_code, country_locked, last_connected_at, created_at
		FROM hosts
		ORDER BY is_temporary ASC, last_connected_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hosts []Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}

func (r *HostsRepo) GetByID(ctx context.Context, id string) (*Host, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, name, hostname, port, username, key_id, jump_host_id, env_tag, tab_color, is_temporary, country_code, country_locked, last_connected_at, created_at
		FROM hosts WHERE id = ?`, id)
	h, err := scanHost(row)
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// SetCountry сохраняет страну сервера. locked=true означает ручной выбор:
// автоматическое определение больше не меняет флаг.
func (r *HostsRepo) SetCountry(ctx context.Context, id, code string, locked bool) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE hosts SET country_code = ?, country_locked = ? WHERE id = ?`,
		strings.ToUpper(code), boolToInt(locked), id)
	return err
}

// SetCountryIfUnlocked применяет ответ, только если адрес всё ещё тот же
// и пользователь за время запроса не выбрал флаг вручную.
func (r *HostsRepo) SetCountryIfUnlocked(ctx context.Context, id, hostname, code string) (bool, error) {
	code = strings.ToUpper(code)
	res, err := r.db.ExecContext(ctx,
		`UPDATE hosts SET country_code = ? WHERE id = ? AND hostname = ? AND country_locked = 0 AND country_code <> ?`,
		code, id, hostname, code)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *HostsRepo) TouchLastConnected(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE hosts SET last_connected_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return err
}

func (r *HostsRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM hosts WHERE id = ?`, id)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanHost(s scanner) (Host, error) {
	var h Host
	var keyID, jumpID sql.NullString
	var lastConn sql.NullTime
	var isTemp, isLocked int

	err := s.Scan(
		&h.ID, &h.Name, &h.Hostname, &h.Port, &h.Username,
		&keyID, &jumpID, &h.EnvTag, &h.TabColor, &isTemp, &h.CountryCode, &isLocked, &lastConn, &h.CreatedAt,
	)
	if err != nil {
		return h, err
	}
	if keyID.Valid {
		h.KeyID = &keyID.String
	}
	if jumpID.Valid {
		h.JumpHostID = &jumpID.String
	}
	if lastConn.Valid {
		h.LastConnectedAt = &lastConn.Time
	}
	h.IsTemporary = isTemp == 1
	h.CountryLocked = isLocked == 1
	return h, nil
}
