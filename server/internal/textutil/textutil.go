// Package textutil provides the JavaScript-compatible text helpers
// Byline's checkers need to match today's Node scripts exactly: Unicode
// whitespace normalization, UTF-16 code unit offsets, the rounding
// Number.prototype.toFixed does, number formatting, and the lookbehind
// sentence split RE2 can't express as a regex.
package textutil

import (
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Normalize turns CRLF into LF, then turns every character JavaScript's \s
// matches and Go's \s doesn't into a plain space.
func Normalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isJSOnlySpace(r) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isJSOnlySpace(r rune) bool {
	switch r {
	case 0x000B, 0x00A0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func utf16Width(r rune) int {
	if r > 0xFFFF {
		return 2
	}
	return 1
}

// Index16 converts a byte index into s into a UTF-16 code unit index, the
// way the old Node scripts counted offsets (a rune above U+FFFF counts 2).
func Index16(s string, byteIdx int) int {
	units := 0
	for i, r := range s {
		if i >= byteIdx {
			break
		}
		units += utf16Width(r)
	}
	return units
}

// unitToByteFloor returns the byte offset of the rune whose UTF-16 span
// contains code unit position pos, floored to that rune's start so a
// position landing inside a surrogate pair never splits it. A pos at or
// past s's UTF-16 length returns len(s).
func unitToByteFloor(s string, pos int) int {
	if pos <= 0 {
		return 0
	}
	u := 0
	for i, r := range s {
		w := utf16Width(r)
		if pos < u+w {
			return i
		}
		u += w
	}
	return len(s)
}

// Slice16 slices s by UTF-16 code unit offsets, the way the old Node
// scripts sliced strings. to is clamped to s's UTF-16 length; a from or to
// that would cut a surrogate pair (a rune above U+FFFF) in half instead
// floors to that rune's start, so the rune is dropped rather than split.
func Slice16(s string, from, to int) string {
	if from < 0 {
		from = 0
	}
	if to < from {
		return ""
	}
	bFrom := unitToByteFloor(s, from)
	bTo := unitToByteFloor(s, to)
	if bTo < bFrom {
		bTo = bFrom
	}
	return s[bFrom:bTo]
}

// ToFixed rounds x to digits decimal places the way
// Number.prototype.toFixed does: take the exact rational value of x's
// float64 bits (not the decimal x was written with), scale by 10^digits,
// round half away from zero, and scale back. Operating on the exact bits
// reproduces toFixed's known quirks on values like 1.005 and 2.675, whose
// nearest double is a hair below the written decimal.
func ToFixed(x float64, digits int) float64 {
	neg := x < 0
	if neg {
		x = -x
	}
	r := new(big.Rat).SetFloat64(x)
	if r == nil { // NaN or Inf: nothing to round
		if neg {
			return -x
		}
		return x
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	r.Mul(r, new(big.Rat).SetInt(scale))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(r.Num(), r.Denom(), rem)
	if new(big.Int).Mul(rem, big.NewInt(2)).Cmp(r.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	f, _ := new(big.Float).SetInt(q).Float64()
	result := f / math.Pow10(digits)
	if neg {
		result = -result
	}
	return result
}

// FormatNum formats x the way the old Node scripts printed numbers:
// strconv.FormatFloat(x, 'f', -1, 64), except -0 prints as "0".
func FormatNum(x float64) string {
	if x == 0 {
		return "0"
	}
	return strconv.FormatFloat(x, 'f', -1, 64)
}

// closingLines are the generic sign-off openers CutClosingSignature
// recognizes, for a person with no signature_lines of their own configured.
var closingLines = map[string]bool{
	"Thanks,": true, "Thank you,": true, "Best,": true, "Regards,": true,
	"Cheers,": true, "Best regards,": true, "Kind regards,": true,
	"Sincerely,": true, "Thanks!": true, "Thank you!": true,
}

// CutClosingSignature finds a generic closing line (one of "Thanks,",
// "Best,", "Regards," and similar, alone on its own line) that is followed
// by at most 4 further lines, each 6 words or fewer, and nothing else in s
// (trailing blank lines are allowed). It returns the byte offset in s where
// the closing line starts, or -1 if s has no such signature.
func CutClosingSignature(s string) int {
	lines := strings.Split(s, "\n")
	offset := 0
	offsets := make([]int, len(lines))
	for i, l := range lines {
		offsets[i] = offset
		offset += len(l) + 1
	}
	for i, l := range lines {
		if !closingLines[strings.TrimSpace(l)] {
			continue
		}
		// The sign-off block is the run of non-blank lines right after the
		// closing line; a blank line inside it ends the block, and
		// anything past the block must be blank too, or this isn't really
		// the end of the message.
		rest := lines[i+1:]
		blockEnd := 0
		for blockEnd < len(rest) && strings.TrimSpace(rest[blockEnd]) != "" {
			blockEnd++
		}
		block := rest[:blockEnd]
		if len(block) > 4 {
			continue
		}
		ok := true
		for _, r := range block {
			if len(strings.Fields(r)) > 6 {
				ok = false
				break
			}
		}
		for _, r := range rest[blockEnd:] {
			if strings.TrimSpace(r) != "" {
				ok = false
				break
			}
		}
		if ok {
			return offsets[i]
		}
	}
	return -1
}

// SignatureShaped reports whether lines are a sign-off block: 5 or fewer
// non-blank lines of 12 words or fewer each, 30 words in all, so new
// content can't go out unchecked behind a line that starts with the
// person's name.
func SignatureShaped(lines []string) bool {
	n, total := 0, 0
	for _, l := range lines {
		f := len(strings.Fields(l))
		if f == 0 {
			continue
		}
		n++
		total += f
		if n > 5 || f > 12 || total > 30 {
			return false
		}
	}
	return true
}

var (
	blankLineRe = regexp.MustCompile(`\n[ \t]*\n`)
	// signOffTrailerRe is a line that can follow a sign-off without being body
	// text: a P.S., quoted text, a forwarded header, or a notice.
	signOffTrailerRe = regexp.MustCompile(`(?i)^(?:>|p\.?s\.?(?:\s|:|$)|on .{1,160} wrote:$|(?:from|sent|to|cc|subject):|-{2,}\s*(?:original message|forwarded)|sent from\b|this (?:e-?mail|message)\b)`)
	// proseLineRe is a heading or a line that ends like a sentence, which a
	// signature line (a name, a title, a phone) does not.
	proseLineRe = regexp.MustCompile(`^#|[.!?:]$`)
)

// ClosingBlock reports whether tail, the text from a signature cue to the
// end of the draft, is a sign-off and so not body text. It is one of:
//   - a closing line ("Cheers,", "Thanks!", or "Cheers, Morgan" on one line)
//     followed by the sign-off itself and then nothing, a P.S., quoted text
//     or a notice. The sign-off itself starts with one of the person's saved
//     lines (the name) and is either all saved lines, however long, or a
//     short block of lines that do not read as sentences. Body text after
//     the closing line means it is not a sign-off;
//   - lines that are all the person's own saved signature lines, with blank
//     lines between, however long;
//   - one short paragraph (see SignatureShaped).
//
// A byline under a title, or a sentence that opens with the writer's name,
// is none of these as long as body text follows it. For a document (a
// byline, not a sign-off; sample emails, quotes and lists can follow any
// line) only the second kind counts: an ending of saved lines, or nothing.
// shortcut: a closing line not in closingLines, or a name-line sign-off with a
// blank line inside it, is read only if its lines are saved.
func ClosingBlock(tail string, sigLines []string, document bool) bool {
	tail = strings.TrimSpace(tail)
	lines := strings.Split(tail, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	isSaved := func(l string) bool {
		return slices.ContainsFunc(sigLines, func(s string) bool { return strings.Join(strings.Fields(s), " ") == l })
	}
	saved := true
	for _, l := range lines {
		if l != "" && !isSaved(l) {
			saved = false
			break
		}
	}
	if saved || document {
		return saved
	}
	if i := strings.IndexAny(lines[0], ",!"); i >= 0 && closingLines[lines[0][:i+1]] {
		head := lines[1:]
		if rest := strings.TrimSpace(lines[0][i+1:]); rest != "" && !isSaved(lines[0]) {
			head = append([]string{rest}, head...)
		}
		for k, l := range head {
			if signOffTrailerRe.MatchString(l) {
				head = head[:k]
				break
			}
		}
		var body []string
		for _, l := range head {
			if l != "" {
				body = append(body, l)
			}
		}
		if len(body) == 0 {
			return true
		}
		named := slices.ContainsFunc(sigLines, func(s string) bool {
			s = strings.Join(strings.Fields(s), " ")
			return s != "" && strings.HasPrefix(body[0], s)
		})
		allSaved := true
		for _, l := range body {
			if !isSaved(l) {
				allSaved = false
				if proseLineRe.MatchString(l) {
					named = false
				}
			}
		}
		if named && (allSaved || SignatureShaped(body)) {
			return true
		}
	}
	return !blankLineRe.MatchString(tail) && SignatureShaped(lines)
}

// stopWords mirrors draftcheck.mjs's STOP set verbatim. Moved here (round
// 4 change 2) so factlint can share it with draftcheck.
var stopWords = map[string]bool{}

func init() {
	for _, w := range []string{"the", "a", "an", "and", "or", "but", "of", "to", "in", "on", "at", "for", "with", "is", "are", "was",
		"were", "be", "been", "it", "its", "this", "that", "these", "those", "we", "our", "i", "my", "you", "your", "he", "she", "they",
		"as", "by", "from", "not", "no", "do", "does", "did", "has", "have", "had", "will", "would", "can", "could", "so", "if", "then",
		"than", "there", "their", "what", "which", "who", "when", "how", "all", "any", "also", "about", "into", "out", "up", "down",
		"over", "under", "more", "most", "some", "one", "two"} {
		stopWords[w] = true
	}
}

var wordRe = regexp.MustCompile(`[a-z0-9']+`)

// words mirrors draftcheck.mjs's words(): every run of ASCII letters,
// digits or apostrophes, lowercased, including stop words.
func words(s string) []string {
	return wordRe.FindAllString(strings.ToLower(s), -1)
}

// ContentWords mirrors draftcheck.mjs's content(): words(), minus stop
// words and anything two characters or shorter.
func ContentWords(s string) []string {
	ws := words(s)
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		if !stopWords[w] && len(w) > 2 {
			out = append(out, w)
		}
	}
	return out
}

// Piece is one span SplitSentences cuts s into: its text and the byte
// offset in s where it starts.
type Piece struct {
	Text  string
	Start int
}

func isASCIISpaceByte(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}
	return false
}

// SplitSentences splits s the way the old Node scripts did with
// s.split(/(?<=[.!?])\s+|\n\n+/), a lookbehind RE2 can't express: at a run
// of ASCII whitespace whose preceding byte is '.', '!' or '?', or else at a
// run of two or more '\n' anywhere. Empty pieces are kept, as Node keeps
// them.
func SplitSentences(s string) []Piece {
	var pieces []Piece
	pieceStart, i, n := 0, 0, len(s)
	for i < n {
		if i > 0 {
			switch s[i-1] {
			case '.', '!', '?':
				if isASCIISpaceByte(s[i]) {
					j := i
					for j < n && isASCIISpaceByte(s[j]) {
						j++
					}
					pieces = append(pieces, Piece{s[pieceStart:i], pieceStart})
					pieceStart, i = j, j
					continue
				}
			}
		}
		if s[i] == '\n' {
			j := i
			for j < n && s[j] == '\n' {
				j++
			}
			if j-i >= 2 {
				pieces = append(pieces, Piece{s[pieceStart:i], pieceStart})
				pieceStart, i = j, j
				continue
			}
		}
		i++
	}
	pieces = append(pieces, Piece{s[pieceStart:n], pieceStart})
	return pieces
}

// negationWords are the words ReceiptWords keeps although they are stop
// words or too short for ContentWords: dropping one lets a reversed
// sentence ("will not renew") match its opposite ("will renew").
var negationWords = map[string]bool{"not": true, "no": true, "never": true, "none": true, "without": true, "nor": true, "cannot": true}

// ReceiptWords is the word list a send receipt is matched on. It is
// ContentWords plus every negation word and every token that holds a
// digit, whatever its length, so "12", "14" and "Q3" count and a checked
// "not" cannot be dropped or added by the sent copy. It is separate from
// ContentWords on purpose: factlint depends on ContentWords as it is.
func ReceiptWords(s string) []string {
	// Mail and Slack clients type a curly apostrophe, so "won’t" must
	// read as the contracted negation "won't".
	s = apostropheReplacer.Replace(s)
	ws := words(s)
	out := make([]string, 0, len(ws))
	seen := map[string]int{}
	for _, w := range ws {
		switch {
		case IsCriticalReceiptWord(w):
			// The nth use of the same negation or number is "w#n", so the
			// counts of them have to match too: a second "not" added to a
			// sentence that had one is a new word.
			seen[w]++
			if seen[w] > 1 {
				w = w + "#" + strconv.Itoa(seen[w])
			}
			out = append(out, w)
		case !stopWords[w] && len(w) > 2:
			out = append(out, w)
		}
	}
	return out
}

// IsCriticalReceiptWord reports whether w, a ReceiptWords entry, changes
// what a sentence claims when it differs: a negation or a number. A send
// must match the receipt on these exactly, in both directions.
func IsCriticalReceiptWord(w string) bool {
	if i := strings.IndexByte(w, '#'); i > 0 {
		w = w[:i]
	}
	return negationWords[w] || IsContractedNegation(w) || hasDigit(w)
}

// IsContractedNegation reports whether w is a negated contraction such as
// "don't", "isn't" or "won't".
var apostropheReplacer = strings.NewReplacer("\u2019", "'", "\u2018", "'", "&rsquo;", "'", "&#39;", "'", "&#x27;", "'")

func IsContractedNegation(w string) bool {
	return strings.HasSuffix(w, "n't")
}

func hasDigit(w string) bool {
	for _, r := range w {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}
