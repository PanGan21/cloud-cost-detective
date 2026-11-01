package domain

import (
	"regexp"
	"strings"
)

// negativeNumber is a plain negative number, for example -5 or -5.25. A spreadsheet reads it as a number, not a formula.
var negativeNumber = regexp.MustCompile(`^-[0-9]+([.,][0-9]+)?$`)

// SafeCSVText escapes text from a source file that a spreadsheet could run
// as a formula. Text that starts with =, +, -, @, tab, or carriage return
// gets a leading apostrophe. A plain negative number stays as it is.
func SafeCSVText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) && !negativeNumber.MatchString(s) {
		return "'" + s
	}
	return s
}
