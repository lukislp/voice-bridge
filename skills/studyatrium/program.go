package studyatrium

import "strings"

// closeMatchCutoff is the minimum similarity of a fuzzy program name match.
const closeMatchCutoff = 0.75

// findProgramByName finds the program a user named. A name that contains the spoken one, or is
// contained in it, wins first (a shortened "KI" for a longer program name). Otherwise the
// closest name by similarity is taken, which covers small recognition differences: speech
// recognition once turned "Applied Artificial Intelligence" into "applied artifical
// intelligence", one dropped letter that fails a substring check in both directions. It
// returns nil when nothing matches.
func findProgramByName(programs []object, query string) object {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	names := make([]string, len(programs))
	for i, p := range programs {
		names[i] = strings.ToLower(text(p["name"]))
	}
	for i := range programs {
		if name := names[i]; strings.Contains(name, q) || strings.Contains(q, name) {
			return programs[i]
		}
	}
	if i, ok := closeMatch(q, names, closeMatchCutoff); ok {
		return programs[i]
	}
	return nil
}

// programProgress derives (completed ECTS, total ECTS) of a custom program. The program's
// detail only carries the maximum creditable ECTS per group, not progress, so progress is
// computed here: the ECTS of a course count when its group is one of the program's groups and
// its course goal is completed (the signal CourseGoalsIntent uses for "done").
func programProgress(detail object, courses, goals []object) (completed, total int) {
	quotas, ok := detail["groupEctsQuotas"].(object)
	if !ok {
		return 0, 0
	}
	for _, v := range quotas {
		if n, ok := truncate(v); ok {
			total += n
		}
	}
	done := map[string]bool{}
	for _, g := range goals {
		if !truthy(g["completedAt"]) {
			continue
		}
		if k, ok := idKey(g["courseId"]); ok {
			done[k] = true
		}
	}
	for _, c := range courses {
		id, okID := idKey(c["id"])
		group, okGroup := c["group"].(string)
		ects, okECTS := truncate(c["ects"])
		if !okID || !okGroup || !okECTS || !done[id] {
			continue
		}
		if _, inProgram := quotas[group]; inProgram {
			completed += ects
		}
	}
	return completed, total
}
