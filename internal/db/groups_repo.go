package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

var (
	ErrGroupNotFound = errors.New("group not found")
	ErrGroupExists   = errors.New("group already exists")
	// ErrGroupBuiltin защищает prod/stage/dev/infra от переименования и удаления:
	// на имя prod завязано подтверждение входа на production-серверы.
	ErrGroupBuiltin = errors.New("builtin group cannot be renamed or deleted")
)

// HostGroup — группа серверов. Имя группы хранится в hosts.env_tag.
type HostGroup struct {
	Name      string `json:"name"`
	Color     string `json:"color"`
	Builtin   bool   `json:"builtin"`
	SortOrder int    `json:"sort_order"`
	HostCount int    `json:"host_count"`
}

type GroupsRepo struct {
	db *sql.DB
}

func (r *GroupsRepo) List(ctx context.Context) ([]HostGroup, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT g.name, g.color, g.builtin, g.sort_order, COUNT(h.id)
		FROM host_groups g
		LEFT JOIN hosts h ON h.env_tag = g.name
		GROUP BY g.name, g.color, g.builtin, g.sort_order
		ORDER BY g.sort_order, g.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups []HostGroup
	for rows.Next() {
		var g HostGroup
		if err := scanGroup(rows, &g); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, rows.Err()
}

func (r *GroupsRepo) Get(ctx context.Context, name string) (*HostGroup, error) {
	var g HostGroup
	err := scanGroup(r.db.QueryRowContext(ctx, `
		SELECT g.name, g.color, g.builtin, g.sort_order,
		       (SELECT COUNT(*) FROM hosts h WHERE h.env_tag = g.name)
		FROM host_groups g WHERE g.name = ?`, name), &g)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGroupNotFound
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// Create добавляет группу; sort_order ставит её в конец списка.
func (r *GroupsRepo) Create(ctx context.Context, g *HostGroup) error {
	// Имена сравниваем без учёта регистра: иначе рядом со встроенной prod
	// можно создать «Prod» и обойти подтверждение входа на production.
	var exists int
	err := r.db.QueryRowContext(ctx,
		`SELECT 1 FROM host_groups WHERE name = ? COLLATE NOCASE`, g.Name).Scan(&exists)
	if err == nil {
		return ErrGroupExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO host_groups (name, color, builtin, sort_order)
		VALUES (?, ?, ?, COALESCE((SELECT MAX(sort_order) + 1 FROM host_groups), 0))`,
		g.Name, g.Color, boolToInt(g.Builtin))
	if isUniqueViolation(err) {
		return ErrGroupExists
	}
	return err
}

// Update меняет цвет группы и, для пользовательских групп, её имя.
// Переименование переносит все серверы на новое имя в одной транзакции.
func (r *GroupsRepo) Update(ctx context.Context, oldName, newName, color string) (moved int, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var builtin int
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM host_groups WHERE name = ?`, oldName).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrGroupNotFound
		}
		return 0, err
	}
	if newName != oldName {
		if builtin == 1 {
			return 0, ErrGroupBuiltin
		}
		var exists int
		err := tx.QueryRowContext(ctx,
			`SELECT 1 FROM host_groups WHERE name = ? COLLATE NOCASE AND name <> ?`,
			newName, oldName).Scan(&exists)
		if err == nil {
			return 0, ErrGroupExists
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `UPDATE hosts SET env_tag = ? WHERE env_tag = ?`, newName, oldName)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		moved = int(n)
		if _, err := tx.ExecContext(ctx,
			`UPDATE host_groups SET name = ?, color = ? WHERE name = ?`, newName, color, oldName); err != nil {
			if isUniqueViolation(err) {
				return 0, ErrGroupExists
			}
			return 0, err
		}
	} else if _, err := tx.ExecContext(ctx,
		`UPDATE host_groups SET color = ? WHERE name = ?`, color, oldName); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return moved, nil
}

// Delete удаляет пользовательскую группу, перенося её серверы в dev.
func (r *GroupsRepo) Delete(ctx context.Context, name string) (moved int, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var builtin int
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM host_groups WHERE name = ?`, name).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrGroupNotFound
		}
		return 0, err
	}
	if builtin == 1 {
		return 0, ErrGroupBuiltin
	}
	res, err := tx.ExecContext(ctx, `UPDATE hosts SET env_tag = 'dev' WHERE env_tag = ?`, name)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	moved = int(n)
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_groups WHERE name = ?`, name); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return moved, nil
}

func scanGroup(s scanner, g *HostGroup) error {
	var builtin int
	if err := s.Scan(&g.Name, &g.Color, &builtin, &g.SortOrder, &g.HostCount); err != nil {
		return err
	}
	g.Builtin = builtin == 1
	return nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
