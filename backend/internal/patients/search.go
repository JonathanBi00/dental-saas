package patients

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// search is a parsed list search term (design P5). At most the fields for one kind of term are
// set: a date, or digits (number and, from six digits, phone), or a name prefix.
type search struct {
	DOB         *time.Time
	Number      *int32
	PhoneDigits *string
	NamePrefix  *string // lower-cased, LIKE wildcards escaped
}

const minPhoneDigits = 6

var (
	datePattern     = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	digitsPattern   = regexp.MustCompile(`^[0-9]+$`)
	phoneSeparators = strings.NewReplacer(" ", "", "(", "", ")", "", "-", "")
	likeEscaper     = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
)

// parseSearch interprets a trimmed, non-empty search term.
func parseSearch(q string) search {
	if datePattern.MatchString(q) {
		if d, err := time.Parse(dateLayout, q); err == nil {
			return search{DOB: &d}
		}
	}
	digits := phoneSeparators.Replace(strings.TrimPrefix(q, "+"))
	if digitsPattern.MatchString(digits) {
		var s search
		if n, err := strconv.ParseInt(digits, 10, 32); err == nil {
			n32 := int32(n)
			s.Number = &n32
		}
		if len(digits) >= minPhoneDigits {
			s.PhoneDigits = &digits
		}
		return s
	}
	prefix := likeEscaper.Replace(strings.ToLower(q))
	return search{NamePrefix: &prefix}
}
