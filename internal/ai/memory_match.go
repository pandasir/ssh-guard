package ai

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	memoryTerms    = regexp.MustCompile(`[a-z0-9]+|[\p{Han}]+`)
	recurrenceOnly = regexp.MustCompile(`^(?:上次|上一次|之前|这个|那个|问题|故障|毛病|又|再|出现|发生|来了|了|跟|和|一样|same|the|problem|issue|as|last|time|again|it|happened|[\s,，.。!！?？])+$`)
)

// MatchMemory operates exclusively on the supplied verified host document.
// It returns candidate IDs, not content or a selection for automatic sending.
func MatchMemory(m HostMemory, question string) []string {
	query := strings.ToLower(strings.TrimSpace(question))
	if query == "" || len(query) > MaxTextBytes {
		return nil
	}
	again := strings.Contains(query, "上次") || strings.Contains(query, "上一次") || strings.Contains(query, "又出现") ||
		strings.Contains(query, "last time") || memoryMentions(query, "again")
	recent := again && recurrenceOnly.MatchString(query)
	terms := make(map[string]bool)
	for _, word := range memoryTerms.FindAllString(query, -1) {
		terms[word] = true
	}
	for _, pair := range [][2]string{{"磁盘", "disk"}, {"空间", "disk"}, {"内存", "memory"}, {"处理器", "cpu"}, {"容器", "docker"}, {"服务", "service"}} {
		if strings.Contains(query, pair[0]) {
			terms[pair[1]] = true
		}
	}
	type match struct {
		id, project string
		at          time.Time
		score       int
	}
	var tasks, others []match
	var directProject, directService bool
	for _, task := range m.Tasks {
		directProject = directProject || memoryMentions(query, task.Project)
		directService = directService || memoryMentions(query, strings.TrimSuffix(task.Service, ".service"))
	}
	for _, f := range m.Facts {
		directProject = directProject || memoryMentions(query, f.Project)
	}
	for _, b := range m.Runbooks {
		directProject = directProject || memoryMentions(query, b.Project)
	}
	for _, task := range m.Tasks {
		project := strings.ToLower(task.Project)
		if directProject && !memoryMentions(query, project) || directService && !memoryMentions(query, strings.TrimSuffix(task.Service, ".service")) {
			continue
		}
		score := memoryOverlap(query, terms, task.Symptom)
		if score == 0 && (directProject || directService) {
			score = 1
		}
		if score > 0 || recent {
			tasks = append(tasks, match{task.ID, project, task.At, score})
		}
	}
	rank := func(a, b match) int {
		return cmp.Or(cmp.Compare(b.score, a.score), b.at.Compare(a.at), strings.Compare(a.id, b.id))
	}
	slices.SortFunc(tasks, rank)
	var ids []string
	projects := make(map[string]bool)
	for _, item := range tasks {
		// For an unspecific recurrence show the latest comparable incident per
		// project, leaving ambiguous projects for the user to choose between.
		if again && projects[item.project] {
			continue
		}
		ids = append(ids, item.id)
		projects[item.project] = true
	}
	for _, fact := range m.Facts {
		project := strings.ToLower(fact.Project)
		if directProject && !memoryMentions(query, project) || directService && !projects[project] {
			continue
		}
		score := memoryOverlap(query, terms, fact.Value)
		if project != "" && projects[project] || memoryMentions(query, project) {
			score += 2
		}
		if score > 0 {
			others = append(others, match{fact.ID, project, fact.At, score})
		}
	}
	for _, book := range m.Runbooks {
		if directService && !projects[strings.ToLower(book.Project)] {
			continue
		}
		score := memoryOverlap(query, terms, book.Name) + memoryOverlap(query, terms, book.AppliesTo)
		if score > 0 && (!directProject || memoryMentions(query, book.Project)) {
			others = append(others, match{book.ID, book.Project, book.At, score})
		}
	}
	slices.SortFunc(others, rank)
	for _, item := range others {
		ids = append(ids, item.id)
	}
	return ids
}

// Keep similarly named services (api, api-v2, api-v20) separate even when
// Chinese prose immediately precedes or follows an English identifier.
func memoryMentions(query, label string) bool {
	if label == "" {
		return false
	}
	label = strings.ToLower(label)
	part := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' }
	for {
		before, after, ok := strings.Cut(query, label)
		if !ok {
			return false
		}
		if (before == "" || !part(before[len(before)-1])) && (after == "" || !part(after[0])) {
			return true
		}
		query = after
	}
}

func memoryOverlap(query string, terms map[string]bool, value string) int {
	if value == "" {
		return 0
	}
	if memoryMentions(query, value) {
		return 4
	}
	for _, word := range memoryTerms.FindAllString(strings.ToLower(value), -1) {
		if len(word) < 2 || word == "http" || word == "the" || word == "and" {
			continue
		}
		if terms[word] || word[0] >= 128 && len(word) >= 6 && strings.Contains(query, word) {
			return 2
		}
	}
	return 0
}
