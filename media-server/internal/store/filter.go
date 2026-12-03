package store

// 保存的筛选条件（站端）：读 = 自己的 + 全局；写 = 只碰自己的。
// params 只校验「合法 JSON + ≤4KB」，原样存；出参按 JSON 值返回（解析失败原样回字符串）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

const (
	filterNameMax     = 64
	filterParamsBytes = 4096
)

type savedFilterRow struct {
	id       int64
	name     string
	params   sql.NullString
	owner    sql.NullString
	updateAt sql.NullTime
}

func normalizeFilterOwner(owner string) string {
	return strings.TrimSpace(owner)
}

// ListFilters 返回当前 owner 可见的筛选 [{id,name,params}]。
func (s *Store) ListFilters(ctx context.Context, owner string) ([]map[string]any, error) {
	owner = normalizeFilterOwner(owner)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, params, owner_key, update_time
		 FROM media_saved_filter
		 WHERE owner_key IS NULL OR owner_key = ?
		 ORDER BY update_time DESC, id DESC`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var f savedFilterRow
		if err := rows.Scan(&f.id, &f.name, &f.params, &f.owner, &f.updateAt); err != nil {
			return nil, err
		}
		out = append(out, filterView(f))
	}
	return out, rows.Err()
}

// SaveFilter 保存（同名同 owner 覆盖）。
func (s *Store) SaveFilter(ctx context.Context, owner, name, paramsJSON string) (map[string]any, error) {
	nameText := strings.TrimSpace(name)
	if nameText == "" || len([]rune(nameText)) > filterNameMax {
		return nil, ErrBadRequest
	}
	params := strings.TrimSpace(paramsJSON)
	if params == "" || len([]byte(params)) > filterParamsBytes {
		return nil, ErrBadRequest
	}
	if !json.Valid([]byte(params)) {
		return nil, ErrBadRequest
	}
	owner = normalizeFilterOwner(owner)

	var existingID int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM media_saved_filter WHERE name = ? AND owner_key = ? LIMIT 1`, nameText, owner).
		Scan(&existingID)
	created := err == sql.ErrNoRows
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	var id int64
	if created {
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO media_saved_filter (name, params, owner_key, create_time, update_time)
			 VALUES (?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, nameText, params, owner)
		if err != nil {
			return nil, err
		}
		id, _ = res.LastInsertId()
	} else {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_saved_filter SET params = ?, update_time = CURRENT_TIMESTAMP WHERE id = ?`,
			params, existingID); err != nil {
			return nil, err
		}
		id = existingID
	}
	var f savedFilterRow
	err = s.db.QueryRowContext(ctx,
		`SELECT id, name, params, owner_key, update_time FROM media_saved_filter WHERE id = ?`, id).
		Scan(&f.id, &f.name, &f.params, &f.owner, &f.updateAt)
	if err != nil {
		return nil, err
	}
	view := filterView(f)
	view["created"] = created
	return view, nil
}

// DeleteFilter 删除自己的条目；0 行一律 404。
func (s *Store) DeleteFilter(ctx context.Context, owner string, id int64) (map[string]any, error) {
	if id <= 0 {
		return nil, ErrBadRequest
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM media_saved_filter WHERE id = ? AND owner_key = ?`, id, normalizeFilterOwner(owner))
	if err != nil {
		return nil, err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return nil, ErrNotFound
	}
	return map[string]any{"id": id, "deleted": rows}, nil
}

func filterView(f savedFilterRow) map[string]any {
	var params any
	text := strings.TrimSpace(f.params.String)
	if text == "" {
		params = nil
	} else if json.Valid([]byte(text)) {
		var parsed any
		if err := json.Unmarshal([]byte(text), &parsed); err == nil {
			params = parsed
		} else {
			params = text
		}
	} else {
		params = text
	}
	return map[string]any{"id": f.id, "name": f.name, "params": params}
}
