package studyatrium

// The program name matching of the old skill used Python's difflib.get_close_matches. This
// file is a port of the part of difflib it relies on: SequenceMatcher.ratio, the
// Ratcliff/Obershelp similarity 2*M/T, where M is the number of characters in the matching
// blocks found by repeatedly taking the longest common substring and recursing left and right
// of it, and T is the total length of both strings. Ties between equally long blocks go to
// the one that starts first in a, then first in b, as in difflib. Not ported: difflib's
// "autojunk" heuristic, which only applies to strings of 200 or more characters.

// ratio returns the similarity of a and b in [0, 1]; 1 for two empty strings.
func ratio(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	total := len(ra) + len(rb)
	if total == 0 {
		return 1
	}
	return 2 * float64(matchingChars(ra, rb)) / float64(total)
}

type span struct{ alo, ahi, blo, bhi int }

// matchingChars is M of the ratio.
func matchingChars(a, b []rune) int {
	matched := 0
	queue := []span{{0, len(a), 0, len(b)}}
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		i, j, k := longestMatch(a, b, s)
		if k == 0 {
			continue
		}
		matched += k
		if s.alo < i && s.blo < j {
			queue = append(queue, span{s.alo, i, s.blo, j})
		}
		if i+k < s.ahi && j+k < s.bhi {
			queue = append(queue, span{i + k, s.ahi, j + k, s.bhi})
		}
	}
	return matched
}

// longestMatch finds the longest common substring of a[alo:ahi] and b[blo:bhi]; it returns
// its start in a, its start in b and its length (0 when there is none).
func longestMatch(a, b []rune, s span) (besti, bestj, bestsize int) {
	besti, bestj = s.alo, s.blo
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := s.alo; i < s.ahi; i++ {
		for j := s.blo; j < s.bhi; j++ {
			if a[i] != b[j] {
				cur[j+1] = 0
				continue
			}
			k := prev[j] + 1
			cur[j+1] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		prev, cur = cur, prev
		// cur now holds the row before the previous one; the cells outside [blo,bhi) stay 0.
	}
	return besti, bestj, bestsize
}

// closeMatch returns the index of the name most similar to word whose ratio is at least
// cutoff, like difflib.get_close_matches(word, names, n=1, cutoff): the best ratio wins, equal
// ratios go to the name that sorts last, and among identical names the first index is returned.
func closeMatch(word string, names []string, cutoff float64) (int, bool) {
	best, bestScore, found := -1, 0.0, false
	for i, name := range names {
		score := ratio(name, word)
		if score < cutoff {
			continue
		}
		if !found || score > bestScore || (score == bestScore && name > names[best]) {
			best, bestScore, found = i, score, true
		}
	}
	return best, found
}
