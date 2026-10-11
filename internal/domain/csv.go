package domain

import "strings"

// SafeCSVText escapes text from a source file that a spreadsheet could run
// as a formula: text that starts with =, +, -, @, tab, or carriage return
// gets a leading apostrophe.
func SafeCSVText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
