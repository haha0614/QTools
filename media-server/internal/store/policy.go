package store

import (
	"context"
	"sort"
)

// guestRatings 返回游客可见的分级集合（media_rating_policy.guest_visible=1）。
// 每次请求读一次：表只有 3 行，比缓存的失效逻辑更省心。
func (s *Store) guestRatings(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT rating FROM media_rating_policy WHERE guest_visible = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	sort.Strings(out)
	return out, rows.Err()
}
