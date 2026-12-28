package pool

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var versionID = regexp.MustCompile(`(?i)(?:版本\s*[:：]?\s*|#|commit\s+)([0-9a-f]{7,64})\b`)
var label = regexp.MustCompile(`#([\pL\pN_.-]{2,40})`)

func HasSelector(query string) bool {
	return label.MatchString(query) || versionID.MatchString(query)
}

var ignored = map[string]bool{"一下": true, "帮我": true, "可以": true, "给我": true, "生成": true, "一个": true, "项目": true, "文件": true, "目录": true, "如何": true, "请你": true, "当前": true, "写入": true, "使用": true, "读取": true, "内容": true, "请帮": true, "任务": true, "继续": true, "工作": true}

func Tags(s string) []string {
	var out []string
	add := func(t string) {
		if len(out) < 48 && !ignored[t] && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	s = strings.ToLower(versionID.ReplaceAllString(s, " "))
	for _, match := range label.FindAllStringSubmatch(s, 8) {
		if !slices.Contains(out, match[1]) {
			out = append(out, match[1])
		}
	}
	for _, phrase := range []string{"后台处理", "后台执行", "整理一下", "请帮我", "帮我", "生成一份", "写入", "读取文件", "运行命令", "搜索文本", "工作目录", "当前项目"} {
		s = strings.ReplaceAll(s, phrase, " ")
	}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Han, r) || !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '_' && r != '-'
	}) {
		if len(w) > 1 && len(w) <= 64 {
			add(w)
		}
	}
	var prev rune
	for _, r := range s {
		if !unicode.Is(unicode.Han, r) {
			prev = 0
			continue
		}
		if prev != 0 {
			add(string([]rune{prev, r}))
		}
		prev = r
	}
	return out
}

// Candidates returns a bounded, newly constructed routing snapshot. Old commits
// remain addressable even when the latest head is unrelated to the new request.
func (s *Store) Candidates(scope, query string) ([]Version, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Version
	for _, m := range versionID.FindAllStringSubmatch(query, -1) {
		prefix := strings.ToLower(m[1])
		match := ""
		for _, id := range s.byPrefix[scope+"\x00"+prefix[:7]] {
			if strings.HasPrefix(id, prefix) {
				if match != "" {
					return nil, errors.New("版本前缀不唯一，请多提供几位")
				}
				match = id
			}
		}
		if match == "" {
			return nil, errors.New("当前会话找不到指定的上下文版本")
		}
		if !slices.ContainsFunc(out, func(v Version) bool { return v.ID == match }) {
			out = append(out, s.versions[match])
		}
	}
	if len(out) > 4 {
		return nil, errors.New("一次最多选取四个版本")
	}
	if len(out) > 0 {
		return out, nil
	}
	explicit := label.FindAllStringSubmatch(strings.ToLower(query), 8)
	// A named branch contributes only its most recent result. Four unrelated
	// versions of one popular tag must not displace a second requested tag.
	if len(explicit) > 0 {
		for _, m := range explicit {
			hits := s.byTag[scope+"\x00"+m[1]]
			if len(hits) == 0 {
				continue
			}
			id := hits[len(hits)-1]
			if !slices.ContainsFunc(out, func(v Version) bool { return v.ID == id }) {
				out = append(out, s.versions[id])
			}
			if len(out) > 4 {
				return nil, errors.New("一次最多选取四个版本")
			}
		}
		return out, nil
	}
	if strings.Contains(query, "继续刚才") || strings.Contains(query, "继续上次") {
		if id := s.lastEnd[scope]; id != "" {
			return []Version{s.versions[id]}, nil
		}
	}
	scores := map[string]int{}
	for _, tag := range Tags(query) {
		hits := s.byTag[scope+"\x00"+tag]
		for _, id := range hits[max(0, len(hits)-80):] {
			scores[id]++
		}
	}
	for id := range scores {
		out = append(out, s.versions[id])
	}
	slices.SortFunc(out, func(a, b Version) int {
		if scores[a.ID] != scores[b.ID] {
			return scores[b.ID] - scores[a.ID]
		}
		if a.Time != b.Time {
			return cmp.Compare(b.Time, a.Time)
		}
		return strings.Compare(b.ID, a.ID)
	})
	if len(out) == 0 && (strings.Contains(query, "继续") || strings.Contains(query, "刚才") || strings.Contains(query, "上次")) {
		if id := s.lastEnd[scope]; id != "" {
			return []Version{s.versions[id]}, nil
		}
	}
	size := 1
	if strings.Contains(query, "合并") || strings.Contains(query, "综合") || strings.Contains(query, "结合") {
		size = 4
	}
	return out[:min(len(out), size)], nil
}

// Generation changes on insertion, migration or removal. It is process-local.
func (s *Store) Generation() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

func (s *Store) Recent(scope string, limit int) []Version {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Version
	ids := s.byScope[scope]
	for i := len(ids) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.versions[ids[i]])
	}
	return out
}
