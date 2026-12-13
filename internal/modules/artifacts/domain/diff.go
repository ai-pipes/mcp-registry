package domain

import (
	"fmt"
	"strings"
)

const (
	diffContext   = 4
	diffSeparator = "==================================================================="
)

// UnifiedPatch is the line diff of oldText into newText in the shape of jsdiff's
// createTwoFilesPatch(path, path, old, new): an `Index:` header, then hunks with 4 lines of
// context (hunks at most 8 equal lines apart are one). Lines are split after "\n" and compared
// with their terminator, so a text that gains or loses its final newline changes its last line.
// The patch is a shortest edit script (Myers); ok is false, and the patch empty, when that needs
// more than maxEdits added and removed lines together, which bounds the work to O(N*maxEdits).
// A negative maxEdits means no bound. Identical texts give the header only.
func UnifiedPatch(path, oldText, newText string, maxEdits int) (patch string, ok bool) {
	a, b := splitLines(oldText), splitLines(newText)
	ops, ok := diffLines(a, b, maxEdits)
	if !ok {
		return "", false
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Index: %s\n%s\n--- %s\n+++ %s\n", path, diffSeparator, path, path)
	writeHunks(&out, ops, a, b)
	return out.String(), true
}

// splitLines cuts text after each "\n"; a last line without one is kept as it is.
func splitLines(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

// diffLines is the edit script of a into b: one byte per step, ' ' (both have the line), '-' (only
// a) or '+' (only b), in order.
func diffLines(a, b []string, maxEdits int) ([]byte, bool) {
	ops := make([]byte, 0, len(a)+len(b))
	// the half-steps of the search: a path of D edits is found after ceil(D/2) of them
	limit := (maxEdits + 1) / 2
	if maxEdits < 0 {
		limit = -1
	}
	if !diffRange(&ops, a, b, limit, maxEdits) {
		return nil, false
	}
	deletionsFirst(ops)
	return ops, true
}

// deletionsFirst reorders every maximal run of changes to all '-' then all '+', as jsdiff, git and
// GNU diff print them. Any order of a run is a valid script: the run touches no equal line.
func deletionsFirst(ops []byte) {
	for i := 0; i < len(ops); {
		if ops[i] == ' ' {
			i++
			continue
		}
		j, dels := i, 0
		for j < len(ops) && ops[j] != ' ' {
			if ops[j] == '-' {
				dels++
			}
			j++
		}
		for k := i; k < j; k++ {
			if k-i < dels {
				ops[k] = '-'
			} else {
				ops[k] = '+'
			}
		}
		i = j
	}
}

// diffRange appends the edit script of a into b to ops. It trims the common ends, then splits the
// rest at the middle snake of a shortest script and recurses on both sides (Myers 1986, linear
// space). limit (half-steps) and maxEdits bound only the first, whole-text search; inside, the
// halves are cheaper than the whole and unbounded.
func diffRange(ops *[]byte, a, b []string, limit, maxEdits int) bool {
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	*ops = appendN(*ops, ' ', prefix)
	a, b = a[prefix:], b[prefix:]
	suffix := 0
	for suffix < len(a) && suffix < len(b) && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	a, b = a[:len(a)-suffix], b[:len(b)-suffix]
	defer func() { *ops = appendN(*ops, ' ', suffix) }()
	switch {
	case len(a) == 0:
		*ops = appendN(*ops, '+', len(b))
		return limit < 0 || len(b) <= maxEdits
	case len(b) == 0:
		*ops = appendN(*ops, '-', len(a))
		return limit < 0 || len(a) <= maxEdits
	}
	x, y, u, v, d, ok := middleSnake(a, b, limit)
	if !ok || (limit >= 0 && d > maxEdits) {
		return false
	}
	if !diffRange(ops, a[:x], b[:y], -1, 0) {
		return false
	}
	*ops = appendN(*ops, ' ', u-x)
	return diffRange(ops, a[u:], b[v:], -1, 0)
}

func appendN(ops []byte, op byte, n int) []byte {
	for ; n > 0; n-- {
		ops = append(ops, op)
	}
	return ops
}

// middleSnake finds the middle snake of a shortest edit script of a into b: the diagonal run
// (x,y)-(u,v) where the forward search from the start and the reverse search from the end meet,
// and d, the length of the whole script. limit caps the half-steps searched (< 0: no cap); ok is
// false when no script that short exists.
func middleSnake(a, b []string, limit int) (x, y, u, v, d int, ok bool) {
	n, m := len(a), len(b)
	delta := n - m
	most := (n + m + 1) / 2
	if limit >= 0 && limit < most {
		most = limit
	}
	off := most + 1
	vf := make([]int, 2*most+3) // furthest x on each forward diagonal
	vb := make([]int, 2*most+3) // furthest reverse x on each reverse diagonal
	for step := 0; step <= most; step++ {
		for k := -step; k <= step; k += 2 {
			var fx int
			if k == -step || (k != step && vf[off+k-1] < vf[off+k+1]) {
				fx = vf[off+k+1]
			} else {
				fx = vf[off+k-1] + 1
			}
			sx, sy := fx, fx-k
			fy := sy
			for fx < n && fy < m && a[fx] == b[fy] {
				fx++
				fy++
			}
			vf[off+k] = fx
			if delta&1 == 1 {
				if kb := delta - k; kb >= -(step-1) && kb <= step-1 && fx >= n-vb[off+kb] {
					return sx, sy, fx, fy, 2*step - 1, true
				}
			}
		}
		for k := -step; k <= step; k += 2 {
			var rx int
			if k == -step || (k != step && vb[off+k-1] < vb[off+k+1]) {
				rx = vb[off+k+1]
			} else {
				rx = vb[off+k-1] + 1
			}
			sx, sy := rx, rx-k
			ry := sy
			for rx < n && ry < m && a[n-1-rx] == b[m-1-ry] {
				rx++
				ry++
			}
			vb[off+k] = rx
			if delta&1 == 0 {
				if kf := delta - k; kf >= -step && kf <= step && n-rx <= vf[off+kf] {
					return n - rx, m - ry, n - sx, m - sy, 2 * step, true
				}
			}
		}
	}
	return 0, 0, 0, 0, 0, false
}

// writeHunks writes the hunks of the edit script: each change with up to diffContext equal lines
// around it, changes at most 2*diffContext equal lines apart sharing a hunk.
func writeHunks(out *strings.Builder, ops []byte, a, b []string) {
	// line positions (0-based) before each op
	oldAt := make([]int, len(ops)+1)
	newAt := make([]int, len(ops)+1)
	for i, op := range ops {
		oldAt[i+1], newAt[i+1] = oldAt[i], newAt[i]
		if op != '+' {
			oldAt[i+1]++
		}
		if op != '-' {
			newAt[i+1]++
		}
	}
	for i := 0; i < len(ops); {
		for i < len(ops) && ops[i] == ' ' {
			i++
		}
		if i == len(ops) {
			return
		}
		from := max(i-diffContext, 0)
		// extend while the next change is within 2*diffContext equal lines
		end := i
		for {
			for end < len(ops) && ops[end] != ' ' {
				end++
			}
			gap := 0
			for end+gap < len(ops) && ops[end+gap] == ' ' {
				gap++
			}
			if end+gap < len(ops) && gap <= 2*diffContext {
				end += gap
				continue
			}
			end = min(end+diffContext, end+gap)
			break
		}
		writeHunk(out, ops[from:end], oldAt[from], newAt[from], a, b)
		i = end
	}
}

// writeHunk writes one hunk whose ops start at the given 0-based old and new line.
func writeHunk(out *strings.Builder, ops []byte, oldLine, newLine int, a, b []string) {
	oldCount, newCount := 0, 0
	for _, op := range ops {
		if op != '+' {
			oldCount++
		}
		if op != '-' {
			newCount++
		}
	}
	oldStart, newStart := oldLine+1, newLine+1
	if oldCount == 0 {
		oldStart--
	}
	if newCount == 0 {
		newStart--
	}
	fmt.Fprintf(out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, op := range ops {
		var line string
		if op == '+' {
			line, newLine = b[newLine], newLine+1
		} else {
			line, oldLine = a[oldLine], oldLine+1
			if op == ' ' {
				newLine++
			}
		}
		out.WriteByte(op)
		out.WriteString(line)
		if !strings.HasSuffix(line, "\n") {
			out.WriteString("\n\\ No newline at end of file\n")
		}
	}
}
