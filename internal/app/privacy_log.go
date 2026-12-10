package app

import (
	"cmp"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Azd325/router-axi/internal/tr064"
)

type logName struct{ value, placeholder string }

type logSpan struct {
	start, end  int
	placeholder string
}

var (
	logMAC   = regexp.MustCompile(`(?i)(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}`)
	logEmail = regexp.MustCompile(`[\p{L}\p{N}._%+-]+@[\p{L}\p{N}.-]+\.\p{L}{2,}`)
	logIPv4  = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)
	logIPv6  = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f]*:[0-9A-Fa-f:.]*`)
	// A MyFRITZ address names the owner's router from anywhere.
	logHostname = regexp.MustCompile(`(?i)[a-z0-9-]+(?:\.[a-z0-9-]+)*\.myfritz\.(?:net|link)(?::\d+)?`)
	// International, leading-zero national, and any run long enough to be a
	// subscriber or customer number. Dates and times match none of them.
	logPhone = regexp.MustCompile(`\+\d(?:[ /()-]?\d){4,}|\b0\d(?:[ /-]?\d){3,}\b|\b\d{5,}\b`)
	// A line speed such as "109342/42452 kbit/s" has the length of a number but is none.
	logBitRate = regexp.MustCompile(`(?i)\b\d+(?:\s*/\s*\d+)?\s*[kmg]bit/s`)
	// The first group is the value: short own numbers, and account names the
	// router does not report, are recognizable only by the word before them.
	logNumberAfterWord = regexp.MustCompile(`(?i)(?:rufnummer|number)\s*:?\s+(\d{3,})`)
	logUserAfterWord   = regexp.MustCompile(`(?:\b[Bb]enutzers?|\bBenutzername|\b[Uu]ser(?:name)?)\s*:?\s+([\p{L}\p{N}_@\\-]+(?:\.[\p{L}\p{N}_@\\-]+)*)`)
)

// redactEventLog replaces identifying values in the free text of each line. All
// matches are found in the original text and then joined, so one replacement
// never hides part of another value from its rule.
func redactEventLog(result tr064.EventLog, names []logName) (tr064.EventLog, bool) {
	patterns := make([]*regexp.Regexp, 0, len(names))
	placeholders := make([]string, 0, len(names))
	for _, name := range names {
		if utf8.RuneCountInString(strings.TrimSpace(name.value)) < 2 {
			continue
		}
		patterns = append(patterns, regexp.MustCompile(`(?i)`+regexp.QuoteMeta(strings.TrimSpace(name.value))))
		placeholders = append(placeholders, name.placeholder)
	}
	hid := false
	lines := slices.Clone(result.Lines)
	for i := range lines {
		text := lines[i].Text
		var spans []logSpan
		add := func(start, end int, placeholder string) {
			spans = append(spans, logSpan{start, end, placeholder})
		}
		for n, pattern := range patterns {
			// FindAll would skip a match that overlaps a rejected one.
			for from := 0; from < len(text); {
				match := pattern.FindStringIndex(text[from:])
				if match == nil {
					break
				}
				start, end := from+match[0], from+match[1]
				if wholeWord(text, start, end) {
					add(start, end, placeholders[n])
				}
				_, size := utf8.DecodeRuneInString(text[start:])
				from = start + size
			}
		}
		for _, rule := range []struct {
			pattern     *regexp.Regexp
			placeholder string
		}{{logMAC, "<mac>"}, {logEmail, "<email>"}, {logHostname, "<hostname>"}} {
			for _, match := range rule.pattern.FindAllStringIndex(text, -1) {
				add(match[0], match[1], rule.placeholder)
			}
		}
		rates := logBitRate.FindAllStringIndex(text, -1)
		for _, match := range logPhone.FindAllStringIndex(text, -1) {
			if !slices.ContainsFunc(rates, func(rate []int) bool { return rate[0] <= match[0] && match[1] <= rate[1] }) {
				add(match[0], match[1], "<phone>")
			}
		}
		for _, match := range logIPv4.FindAllStringIndex(text, -1) {
			if _, err := netip.ParseAddr(text[match[0]:match[1]]); err == nil {
				add(match[0], match[1], "<ip>")
			}
		}
		for _, match := range logIPv6.FindAllStringIndex(text, -1) {
			if start, end, ok := ipv6Within(text, match[0], match[1]); ok {
				add(start, end, "<ip>")
			}
		}
		for _, match := range logNumberAfterWord.FindAllStringSubmatchIndex(text, -1) {
			add(match[2], match[3], "<phone>")
		}
		for _, match := range logUserAfterWord.FindAllStringSubmatchIndex(text, -1) {
			add(match[2], match[3], "<user>")
		}
		if len(spans) > 0 {
			lines[i].Text = replaceSpans(text, spans)
			hid = true
		}
	}
	result.Lines = lines
	return result, hid
}

func wholeWord(text string, start, end int) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	after, _ := utf8.DecodeRuneInString(text[end:])
	return !word(before) && !word(after)
}

// ipv6Within drops the sentence punctuation a candidate can pick up on either side.
func ipv6Within(text string, start, end int) (int, int, bool) {
	for _, from := range []int{start, start + 1} {
		for to := end; to > from; to-- {
			if _, err := netip.ParseAddr(text[from:to]); err == nil {
				return from, to, true
			}
			if last := text[to-1]; last != '.' && last != ':' {
				break
			}
		}
		if text[start] != ':' {
			break
		}
	}
	return 0, 0, false
}

func replaceSpans(text string, spans []logSpan) string {
	// The longest of the matches starting at one position names it.
	slices.SortStableFunc(spans, func(a, b logSpan) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end))
	})
	var out strings.Builder
	done := 0
	for i := 0; i < len(spans); {
		current := spans[i]
		for i++; i < len(spans) && spans[i].start < current.end; i++ {
			current.end = max(current.end, spans[i].end)
		}
		out.WriteString(text[done:current.start])
		out.WriteString(current.placeholder)
		done = current.end
	}
	out.WriteString(text[done:])
	return out.String()
}
