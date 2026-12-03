package store

// 管理端写接口（第二段）：工作室 CRUD、人物 CRUD（基础字段）。

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// StudioPatch 用 Set 标记「字段出现过」（JSON 里显式 null = 清空）。
type StudioPatch struct {
	Name       *string
	NameSet    bool
	Alias      *string
	AliasSet   bool
	Note       *string
	NoteSet    bool
	AvatarPath *string
	AvatarSet  bool
	Sort       *int
	SortSet    bool
	Hidden     *bool
	HiddenSet  bool
}

// PersonPatch 同上（基础字段 + avatarPath + 14 个资料字段）。
type PersonPatch struct {
	Name        *string
	NameSet     bool
	Alias       *string
	AliasSet    bool
	Note        *string
	NoteSet     bool
	Gender      *string
	GenderSet   bool
	Birthday    *string
	BirthdaySet bool
	AvatarPath  *string
	AvatarSet   bool

	Measurements    *string
	MeasurementsSet bool
	CareerStart     *int
	CareerStartSet  bool
	CareerEnd       *int
	CareerEndSet    bool
	Tattoos         *string
	TattoosSet      bool
	Piercings       *string
	PiercingsSet    bool
	Ethnicity       *string
	EthnicitySet    bool
	HairColor       *string
	HairColorSet    bool
	EyeColor        *string
	EyeColorSet     bool
	HeightCm        *int
	HeightCmSet     bool
	WeightKg        *int
	WeightKgSet     bool
	FakeBoobs       *bool
	FakeBoobsSet    bool
	Nationality     *string
	NationalitySet  bool
	Twitter         *string
	TwitterSet      bool
	Instagram       *string
	InstagramSet    bool
}

// ProfileSet 是否有任意资料字段出现（决定更新时是否整列写一遍）。
func (p PersonPatch) ProfileSet() bool {
	return p.MeasurementsSet || p.CareerStartSet || p.CareerEndSet || p.TattoosSet || p.PiercingsSet ||
		p.EthnicitySet || p.HairColorSet || p.EyeColorSet || p.HeightCmSet || p.WeightKgSet ||
		p.FakeBoobsSet || p.NationalitySet || p.TwitterSet || p.InstagramSet
}

func trimOrNil(v *string) *string {
	if v == nil {
		return nil
	}
	text := strings.TrimSpace(*v)
	if text == "" {
		return nil
	}
	return &text
}

func limitText(v *string, max int, field string) (*string, error) {
	clean := trimOrNil(v)
	if clean != nil && len([]rune(*clean)) > max {
		return nil, NewError(400, field+" 最长 "+itoaSmall(max)+" 个字符")
	}
	return clean, nil
}

func checkAvatarPath(v *string) (*string, error) {
	path := trimOrNil(v)
	if path == nil {
		return nil, nil
	}
	if len([]rune(*path)) > 400 {
		return nil, NewError(400, "avatarPath 最长 400 个字符")
	}
	lower := strings.ToLower(*path)
	ok := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		(strings.HasPrefix(*path, "/") && !strings.HasPrefix(lower, "//"))
	if !ok {
		return nil, NewError(400, "avatarPath 必须是 http(s) URL 或站内绝对路径（以 / 开头）: "+*path)
	}
	return path, nil
}

// ---- 人物资料字段（media_person 上 14 个真实列） ----

// personProfile 是 14 个资料列的取值（nil = NULL）。
type personProfile struct {
	Measurements *string
	CareerStart  *int
	CareerEnd    *int
	Tattoos      *string
	Piercings    *string
	Ethnicity    *string
	HairColor    *string
	EyeColor     *string
	HeightCm     *int
	WeightKg     *int
	FakeBoobs    *bool
	Nationality  *string
	Twitter      *string
	Instagram    *string
}

// apply 把补丁里出现的资料字段写进 p 并校验（新建与更新共用一段实现）。
// 跨字段比较用「合并后的有效值」：只提交 careerEnd 时也拿库里的 careerStart 比。
func (p *personProfile) apply(patch PersonPatch) error {
	var err error
	if patch.MeasurementsSet {
		if p.Measurements, err = limitText(patch.Measurements, 128, "measurements"); err != nil {
			return err
		}
	}
	if patch.CareerStartSet {
		if p.CareerStart, err = checkRange(patch.CareerStart, 1900, 2100, "careerStart"); err != nil {
			return err
		}
	}
	if patch.CareerEndSet {
		if p.CareerEnd, err = checkRange(patch.CareerEnd, 1900, 2100, "careerEnd"); err != nil {
			return err
		}
	}
	if patch.TattoosSet {
		if p.Tattoos, err = limitText(patch.Tattoos, 255, "tattoos"); err != nil {
			return err
		}
	}
	if patch.PiercingsSet {
		if p.Piercings, err = limitText(patch.Piercings, 255, "piercings"); err != nil {
			return err
		}
	}
	if patch.EthnicitySet {
		if p.Ethnicity, err = limitText(patch.Ethnicity, 32, "ethnicity"); err != nil {
			return err
		}
	}
	if patch.HairColorSet {
		if p.HairColor, err = limitText(patch.HairColor, 32, "hairColor"); err != nil {
			return err
		}
	}
	if patch.EyeColorSet {
		if p.EyeColor, err = limitText(patch.EyeColor, 32, "eyeColor"); err != nil {
			return err
		}
	}
	if patch.HeightCmSet {
		if p.HeightCm, err = checkRange(patch.HeightCm, 100, 250, "heightCm"); err != nil {
			return err
		}
	}
	if patch.WeightKgSet {
		if p.WeightKg, err = checkRange(patch.WeightKg, 30, 200, "weightKg"); err != nil {
			return err
		}
	}
	if patch.FakeBoobsSet {
		p.FakeBoobs = patch.FakeBoobs
	}
	if patch.NationalitySet {
		if p.Nationality, err = limitText(patch.Nationality, 64, "nationality"); err != nil {
			return err
		}
	}
	if patch.TwitterSet {
		if p.Twitter, err = limitText(patch.Twitter, 128, "twitter"); err != nil {
			return err
		}
	}
	if patch.InstagramSet {
		if p.Instagram, err = limitText(patch.Instagram, 128, "instagram"); err != nil {
			return err
		}
	}
	if p.CareerStart != nil && p.CareerEnd != nil && *p.CareerEnd < *p.CareerStart {
		return NewError(400, "careerEnd 必须 >= careerStart（"+itoaSmall(*p.CareerEnd)+" < "+itoaSmall(*p.CareerStart)+"）")
	}
	return nil
}

// sets 返回 14 列的 SET 片段与参数：一次写全列，避免半成品行（同 Java profileOf + updatePersonProfile）。
func (p *personProfile) sets() ([]string, []any) {
	cols := []string{"measurements", "career_start", "career_end", "tattoos", "piercings", "ethnicity",
		"hair_color", "eye_color", "height_cm", "weight_kg", "fake_boobs", "nationality", "twitter", "instagram"}
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c + " = ?"
	}
	return out, []any{
		nullStr(p.Measurements), nullIntArg(p.CareerStart), nullIntArg(p.CareerEnd),
		nullStr(p.Tattoos), nullStr(p.Piercings), nullStr(p.Ethnicity),
		nullStr(p.HairColor), nullStr(p.EyeColor), nullIntArg(p.HeightCm), nullIntArg(p.WeightKg),
		nullBoolArg(p.FakeBoobs), nullStr(p.Nationality), nullStr(p.Twitter), nullStr(p.Instagram),
	}
}

// loadPersonProfile 读库里现存的 14 个资料字段（更新时作为未出现字段的兜底值）。
func (s *Store) loadPersonProfile(ctx context.Context, id int64) (personProfile, error) {
	var (
		p                                                    personProfile
		measurements, tattoos, piercings, ethnicity          sql.NullString
		hairColor, eyeColor, nationality, twitter, instagram sql.NullString
		careerStart, careerEnd, heightCm, weightKg           sql.NullInt64
		fakeBoobs                                            sql.NullBool
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT measurements, career_start, career_end, tattoos, piercings, ethnicity, hair_color,
		        eye_color, height_cm, weight_kg, fake_boobs, nationality, twitter, instagram
		 FROM media_person WHERE id = ?`, id).
		Scan(&measurements, &careerStart, &careerEnd, &tattoos, &piercings, &ethnicity,
			&hairColor, &eyeColor, &heightCm, &weightKg, &fakeBoobs, &nationality, &twitter, &instagram)
	if err != nil {
		return p, err
	}
	p.Measurements = strPtr(measurements)
	p.CareerStart = intPtrOf(careerStart)
	p.CareerEnd = intPtrOf(careerEnd)
	p.Tattoos = strPtr(tattoos)
	p.Piercings = strPtr(piercings)
	p.Ethnicity = strPtr(ethnicity)
	p.HairColor = strPtr(hairColor)
	p.EyeColor = strPtr(eyeColor)
	p.HeightCm = intPtrOf(heightCm)
	p.WeightKg = intPtrOf(weightKg)
	if fakeBoobs.Valid {
		flag := fakeBoobs.Bool
		p.FakeBoobs = &flag
	}
	p.Nationality = strPtr(nationality)
	p.Twitter = strPtr(twitter)
	p.Instagram = strPtr(instagram)
	return p, nil
}

func intPtrOf(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

func nullBoolArg(v *bool) any {
	if v == nil {
		return nil
	}
	if *v {
		return 1
	}
	return 0
}

// checkRange 值域校验（null 表示清空，与 Java checkRange 同文案）。
func checkRange(v *int, min, max int, field string) (*int, error) {
	if v == nil {
		return nil, nil
	}
	if *v < min || *v > max {
		return nil, NewError(400, field+" 必须在 "+itoaSmall(min)+"-"+itoaSmall(max)+" 之间（null 表示清空）")
	}
	return v, nil
}

func requireStudioName(name *string) (string, error) {
	text := trimOrNil(name)
	if text == nil {
		return "", NewError(400, "name 必填（去首尾空格后 1-64 字符）")
	}
	if len([]rune(*text)) > 64 {
		return "", NewError(400, "name 最长 64 个字符")
	}
	return *text, nil
}

func (s *Store) adminStudioNode(ctx context.Context, id int64) (map[string]any, error) {
	var (
		name    string
		alias   sql.NullString
		note    sql.NullString
		avatar  sql.NullString
		use     sql.NullInt64
		sort    sql.NullInt64
		hidden  sql.NullInt64
		created sql.NullTime
		refs    int64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT st.name, st.alias, st.note, st.avatar_path, st.use_count, st.sort, st.hidden, st.created_at,
		        (SELECT COUNT(*) FROM media_video_studio vs WHERE vs.studio_id = st.id)
		 FROM media_studio st WHERE st.id = ?`, id).
		Scan(&name, &alias, &note, &avatar, &use, &sort, &hidden, &created, &refs)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	node := map[string]any{
		"id":         id,
		"name":       name,
		"alias":      strPtr(alias),
		"note":       strPtr(note),
		"avatarPath": strPtr(avatar),
		"useCount":   use.Int64,
		"videoCount": refs,
		"sort":       sort.Int64,
		"hidden":     hidden.Valid && hidden.Int64 != 0,
	}
	if created.Valid {
		node["createdAt"] = created.Time.Format("2006-01-02")
	} else {
		node["createdAt"] = nil
	}
	return node, nil
}

// CreateStudio 新建工作室。
func (s *Store) CreateStudio(ctx context.Context, patch StudioPatch) (map[string]any, error) {
	if !patch.NameSet {
		return nil, NewError(400, "name 必填（去首尾空格后 1-64 字符）")
	}
	name, err := requireStudioName(patch.Name)
	if err != nil {
		return nil, err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_studio WHERE name = ?`, name).Scan(&exists); err != nil {
		return nil, err
	}
	if exists > 0 {
		return nil, NewError(409, "工作室名已存在: "+name)
	}
	alias, err := limitText(patch.Alias, 128, "alias")
	if err != nil {
		return nil, err
	}
	note, err := limitText(patch.Note, 512, "note")
	if err != nil {
		return nil, err
	}
	avatar, err := checkAvatarPath(patch.AvatarPath)
	if err != nil {
		return nil, err
	}
	var sortVal any
	if patch.Sort != nil {
		sortVal = *patch.Sort
	}
	hiddenVal := 0
	if patch.Hidden != nil && *patch.Hidden {
		hiddenVal = 1
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_studio (name, alias, note, avatar_path, use_count, sort, hidden)
		 VALUES (?, ?, ?, ?, 0, ?, ?)`,
		name, nullStr(alias), nullStr(note), nullStr(avatar), sortVal, hiddenVal)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	InvalidateIndex()
	return s.adminStudioNode(ctx, id)
}

func nullStr(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

// UpdateStudio 局部更新（Set=true 才写；显式 null 清空）。
func (s *Store) UpdateStudio(ctx context.Context, id int64, patch StudioPatch) (map[string]any, error) {
	var currentName string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM media_studio WHERE id = ?`, id).Scan(&currentName)
	if err == sql.ErrNoRows {
		return nil, NewError(404, "工作室不存在: "+itoaSmall(int(id)))
	}
	if err != nil {
		return nil, err
	}
	if !(patch.NameSet || patch.AliasSet || patch.NoteSet || patch.AvatarSet || patch.SortSet || patch.HiddenSet) {
		return nil, NewError(400, "body 里没有任何可改字段（name / alias / note / avatarPath / sort / hidden）")
	}
	sets := []string{}
	args := []any{}
	if patch.NameSet {
		name, err := requireStudioName(patch.Name)
		if err != nil {
			return nil, err
		}
		if name != currentName {
			var otherID int64
			err := s.db.QueryRowContext(ctx, `SELECT id FROM media_studio WHERE name = ? LIMIT 1`, name).Scan(&otherID)
			if err == nil && otherID != id {
				return nil, NewError(409, "工作室名已存在: "+name)
			}
			if err != nil && err != sql.ErrNoRows {
				return nil, err
			}
		}
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if patch.AliasSet {
		v, err := limitText(patch.Alias, 128, "alias")
		if err != nil {
			return nil, err
		}
		sets = append(sets, "alias = ?")
		args = append(args, nullStr(v))
	}
	if patch.NoteSet {
		v, err := limitText(patch.Note, 512, "note")
		if err != nil {
			return nil, err
		}
		sets = append(sets, "note = ?")
		args = append(args, nullStr(v))
	}
	if patch.AvatarSet {
		v, err := checkAvatarPath(patch.AvatarPath)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "avatar_path = ?")
		args = append(args, nullStr(v))
	}
	if patch.SortSet {
		var v any
		if patch.Sort != nil {
			v = *patch.Sort
		}
		sets = append(sets, "sort = ?")
		args = append(args, v)
	}
	if patch.HiddenSet {
		v := 0
		if patch.Hidden != nil && *patch.Hidden {
			v = 1
		}
		sets = append(sets, "hidden = ?")
		args = append(args, v)
	}
	args = append(args, id)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE media_studio SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return s.adminStudioNode(ctx, id)
}

// DeleteStudio 删除工作室（有引用 400）。
func (s *Store) DeleteStudio(ctx context.Context, id int64) (map[string]any, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_studio WHERE id = ?`, id).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, NewError(404, "工作室不存在: "+itoaSmall(int(id)))
	}
	var refs int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_video_studio WHERE studio_id = ?`, id).Scan(&refs); err != nil {
		return nil, err
	}
	if refs > 0 {
		return nil, NewError(400, "工作室仍被 "+itoaSmall(int(refs))+" 个视频引用，不能删除（先解绑再删）")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM media_studio WHERE id = ?`, id); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return map[string]any{"deleted": 1, "id": id}, nil
}

// ---- 人物 ----

func requirePersonName(name *string) (string, error) {
	text := trimOrNil(name)
	if text == nil {
		return "", NewError(400, "name 必填（去首尾空格后 1-64 字符）")
	}
	if len([]rune(*text)) > 64 {
		return "", NewError(400, "name 最长 64 个字符")
	}
	return *text, nil
}

func parseBirthday(v *string) (any, error) {
	text := trimOrNil(v)
	if text == nil {
		return nil, nil
	}
	t, err := time.Parse("2006-01-02", *text)
	if err != nil {
		return nil, NewError(400, "birthday 必须是 yyyy-MM-dd")
	}
	return t.Format("2006-01-02"), nil
}

// CreatePerson 新建人物（重名 409）。
func (s *Store) CreatePerson(ctx context.Context, patch PersonPatch) (map[string]any, error) {
	if !patch.NameSet {
		return nil, NewError(400, "name 必填（去首尾空格后 1-64 字符）")
	}
	name, err := requirePersonName(patch.Name)
	if err != nil {
		return nil, err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_person WHERE name = ?`, name).Scan(&exists); err != nil {
		return nil, err
	}
	if exists > 0 {
		return nil, NewError(409, "人物名已存在: "+name)
	}
	alias, err := limitText(patch.Alias, 128, "alias")
	if err != nil {
		return nil, err
	}
	note, err := limitText(patch.Note, 512, "note")
	if err != nil {
		return nil, err
	}
	gender, err := limitText(patch.Gender, 16, "gender")
	if err != nil {
		return nil, err
	}
	birthday, err := parseBirthday(patch.Birthday)
	if err != nil {
		return nil, err
	}
	avatar, err := checkAvatarPath(patch.AvatarPath)
	if err != nil {
		return nil, err
	}
	prof := personProfile{}
	if err := prof.apply(patch); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_person (name, alias, note, gender, birthday, use_count, avatar_path,
		     measurements, career_start, career_end, tattoos, piercings, ethnicity, hair_color,
		     eye_color, height_cm, weight_kg, fake_boobs, nationality, twitter, instagram)
		 VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		name, nullStr(alias), nullStr(note), nullStr(gender), birthday, nullStr(avatar),
		nullStr(prof.Measurements), nullIntArg(prof.CareerStart), nullIntArg(prof.CareerEnd),
		nullStr(prof.Tattoos), nullStr(prof.Piercings), nullStr(prof.Ethnicity),
		nullStr(prof.HairColor), nullStr(prof.EyeColor), nullIntArg(prof.HeightCm),
		nullIntArg(prof.WeightKg), nullBoolArg(prof.FakeBoobs), nullStr(prof.Nationality),
		nullStr(prof.Twitter), nullStr(prof.Instagram))
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	InvalidateIndex()
	return s.AdminPersonByID(ctx, id)
}

// UpdatePerson 局部更新（基础字段）。
func (s *Store) UpdatePerson(ctx context.Context, id int64, patch PersonPatch) (map[string]any, error) {
	var currentName string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM media_person WHERE id = ?`, id).Scan(&currentName)
	if err == sql.ErrNoRows {
		return nil, NewError(404, "人物不存在: "+itoaSmall(int(id)))
	}
	if err != nil {
		return nil, err
	}
	if !(patch.NameSet || patch.AliasSet || patch.NoteSet || patch.GenderSet || patch.BirthdaySet ||
		patch.AvatarSet || patch.ProfileSet()) {
		return nil, NewError(400, "body 里没有任何可改字段（name / alias / note / gender / birthday / avatarPath"+
			" / measurements / careerStart / careerEnd / tattoos / piercings / ethnicity / hairColor"+
			" / eyeColor / heightCm / weightKg / fakeBoobs / nationality / twitter / instagram）")
	}
	sets := []string{}
	args := []any{}
	if patch.NameSet {
		name, err := requirePersonName(patch.Name)
		if err != nil {
			return nil, err
		}
		if name != currentName {
			var otherID int64
			err := s.db.QueryRowContext(ctx, `SELECT id FROM media_person WHERE name = ? LIMIT 1`, name).Scan(&otherID)
			if err == nil && otherID != id {
				return nil, NewError(409, "人物名已存在: "+name)
			}
			if err != nil && err != sql.ErrNoRows {
				return nil, err
			}
		}
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if patch.AliasSet {
		v, err := limitText(patch.Alias, 128, "alias")
		if err != nil {
			return nil, err
		}
		sets = append(sets, "alias = ?")
		args = append(args, nullStr(v))
	}
	if patch.NoteSet {
		v, err := limitText(patch.Note, 512, "note")
		if err != nil {
			return nil, err
		}
		sets = append(sets, "note = ?")
		args = append(args, nullStr(v))
	}
	if patch.GenderSet {
		v, err := limitText(patch.Gender, 16, "gender")
		if err != nil {
			return nil, err
		}
		sets = append(sets, "gender = ?")
		args = append(args, nullStr(v))
	}
	if patch.BirthdaySet {
		v, err := parseBirthday(patch.Birthday)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "birthday = ?")
		args = append(args, v)
	}
	if patch.AvatarSet {
		v, err := checkAvatarPath(patch.AvatarPath)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "avatar_path = ?")
		args = append(args, nullStr(v))
	}
	if patch.ProfileSet() {
		// 未出现的资料字段沿用库里现值，出现的（含 null）覆盖成新值，然后一次写全 14 列
		prof, err := s.loadPersonProfile(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := prof.apply(patch); err != nil {
			return nil, err
		}
		profileSets, profileArgs := prof.sets()
		sets = append(sets, profileSets...)
		args = append(args, profileArgs...)
	}
	args = append(args, id)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE media_person SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return s.AdminPersonByID(ctx, id)
}

// DeletePerson 删除人物（有引用 400）。
func (s *Store) DeletePerson(ctx context.Context, id int64) (map[string]any, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_person WHERE id = ?`, id).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, NewError(404, "人物不存在: "+itoaSmall(int(id)))
	}
	var videoRefs int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT video_id) FROM media_video_actor WHERE person_id = ?`, id).Scan(&videoRefs); err != nil {
		return nil, err
	}
	var albumRefs int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM (
		   SELECT album_id FROM media_album_person WHERE person_id = ?
		   UNION
		   SELECT id FROM media_album WHERE person_id = ?) x`, id, id).Scan(&albumRefs); err != nil {
		return nil, err
	}
	if videoRefs > 0 || albumRefs > 0 {
		return nil, NewError(400, "人物仍被引用，不能删除：videoCount="+itoaSmall(int(videoRefs))+
			", albumCount="+itoaSmall(int(albumRefs))+"（先解绑再删）")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM media_person WHERE id = ?`, id); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return map[string]any{"deleted": 1, "id": id}, nil
}
