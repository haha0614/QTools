package store

import "context"

// RatingOption 是站端评级档清单的一行：键名与顺序照 Java MediaRating.options()（value 在前、label 在后）。
type RatingOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// StationRatings 返回游客口径下可见的评级档：
// 按 ratingOrder（general → guidance → restricted）遍历固定枚举，
// 跳过 media_rating_policy 里 guest_visible = 0 的档；全被跳过时返回空切片（编码为 []）。
func (s *Store) StationRatings(ctx context.Context) ([]RatingOption, error) {
	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}
	out := []RatingOption{}
	for _, value := range ratingOrder {
		if vis.ratingHidden(value) {
			continue
		}
		out = append(out, RatingOption{Value: value, Label: ratingLabels[value]})
	}
	return out, nil
}
