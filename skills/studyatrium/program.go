package studyatrium

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// closeMatchCutoff is the minimum similarity of a fuzzy program name match, for the whole name
// and for the word by word comparison alike.
const closeMatchCutoff = 0.75

// degreeWords are the words of a degree in a program name ("Informatik B.Sc.", "Data Science
// Master"). A spoken name rarely carries them, and when it does, it says them differently from
// how they are written, so they are left out of the comparison.
var degreeWords = map[string]bool{
	"bsc": true, "msc": true, "ba": true, "ma": true, "beng": true, "meng": true, "mba": true,
	"bachelor": true, "master": true, "studiengang": true,
}

// degreeTails are the second halves of a degree written with a space ("B. Sc.").
var degreeTails = map[string]map[string]bool{
	"b": {"sc": true, "a": true, "eng": true},
	"m": {"sc": true, "a": true, "eng": true, "ba": true},
}

// nameWords splits a program name or a spoken query into lower-case words for matching: dots
// are dropped ("B.Sc." is "bsc"), other punctuation separates words, and the words of a degree
// ("B.Sc.", "Bachelor of Science") are left out unless nothing else remains.
func nameWords(s string) []string {
	s = strings.ReplaceAll(strings.ToLower(s), ".", "")
	words := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	core := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		w := words[i]
		switch {
		case degreeWords[w]:
			// "Bachelor of Science": the "of" and the subject belong to the degree.
			if (w == "bachelor" || w == "master") && i+1 < len(words) && words[i+1] == "of" {
				i = min(i+2, len(words)-1)
			}
		case i+1 < len(words) && degreeTails[w][words[i+1]]:
			i++
		default:
			core = append(core, w)
		}
	}
	if len(core) == 0 {
		return words
	}
	return core
}

// findProgramByName finds the program a user named; nil when nothing matches. Spoken names
// rarely match the written ones exactly, so the comparison runs on nameWords and tries, in
// order, and the first program that matches a step wins:
//
//  1. the same words;
//  2. the query is the initials of the name ("KI" for "Künstliche Intelligenz"), before any
//     containment: "ki" is also inside "Musikinformatik";
//  3. one contains the other, with or without spaces ("KI Informatik" for "Informatik",
//     "wirtschafts informatik" for "Wirtschaftsinformatik"), the contained part at least
//     minContained letters long; of several, the closest;
//  4. the closest whole name by similarity, at least closeMatchCutoff: one dropped letter
//     ("applied artifical intelligence") fails every substring check;
//  5. the name whose words are each close to a spoken word, on average at least
//     closeMatchCutoff: an English name said in German ("artificial intelligenz").
func findProgramByName(programs []object, query string) object {
	q := nameWords(query)
	if len(q) == 0 {
		return nil
	}
	qs, qj := strings.Join(q, " "), strings.Join(q, "")

	words := make([][]string, len(programs))
	spaced := make([]string, len(programs))
	for i, p := range programs {
		words[i] = nameWords(text(p["name"]))
		spaced[i] = strings.Join(words[i], " ")
	}
	for i := range programs {
		if spaced[i] == qs {
			return programs[i]
		}
	}
	for i := range programs {
		if len(words[i]) >= 2 && initials(words[i]) == qj {
			return programs[i]
		}
	}
	// Of several names in a containment, the one closest to the query: "wirtschafts informatik"
	// contains "Informatik" but means "Wirtschaftsinformatik".
	best, bestScore := -1, 0.0
	for i := range programs {
		joined := strings.Join(words[i], "")
		if !contains(spaced[i], qs) && !contains(joined, qj) {
			continue
		}
		if score := ratio(joined, qj); best < 0 || score > bestScore {
			best, bestScore = i, score
		}
	}
	if best >= 0 {
		return programs[best]
	}
	if i, ok := closeMatch(qs, spaced, closeMatchCutoff); ok {
		return programs[i]
	}
	best, bestScore = -1, closeMatchCutoff
	for i := range programs {
		if score := wordCoverage(words[i], q); score >= bestScore && (best < 0 || score > bestScore) {
			best, bestScore = i, score
		}
	}
	if best >= 0 {
		return programs[best]
	}
	return nil
}

// minContained is the shortest part one name may contain of the other: a one or two letter
// query ("a", "in") is inside almost every name and would match one at random.
const minContained = 3

// contains reports whether one of two strings contains the other, the contained one at least
// minContained letters long.
func contains(a, b string) bool {
	if utf8.RuneCountInString(a) < utf8.RuneCountInString(b) {
		a, b = b, a
	}
	return utf8.RuneCountInString(b) >= minContained && strings.Contains(a, b)
}

// initials joins the first letters of words.
func initials(words []string) string {
	var b strings.Builder
	for _, w := range words {
		r := []rune(w)
		b.WriteRune(r[0])
	}
	return b.String()
}

// wordCoverage is how well the spoken words cover a name: for each word of the name the
// similarity of the closest spoken word, averaged over the name's words.
func wordCoverage(name, spoken []string) float64 {
	if len(name) == 0 {
		return 0
	}
	var sum float64
	for _, n := range name {
		var best float64
		for _, s := range spoken {
			best = max(best, ratio(n, s))
		}
		sum += best
	}
	return sum / float64(len(name))
}
