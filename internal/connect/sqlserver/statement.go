package sqlserver

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// refused are words that never run (#98): statements that write or change
// the schema, procedures, SELECT … INTO, permissions, the functions that
// reach another server, and the reserved words that can only start another
// statement (T-SQL doesn't need a ; between two). All but RECEIVE and SEND
// are reserved words, so they can't be unquoted names: a column with one of
// these names is written [Update]. RECEIVE and SEND (Service Broker, #354)
// aren't reserved, so a column named Receive or Send is written [Receive].
var refused = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "TRUNCATE": true,
	"CREATE": true, "ALTER": true, "DROP": true,
	"EXEC": true, "EXECUTE": true, "INTO": true,
	"GRANT": true, "REVOKE": true, "DENY": true,
	"OPENQUERY": true, "OPENROWSET": true, "OPENDATASOURCE": true,
	"BULK": true, "WRITETEXT": true, "UPDATETEXT": true,
	"DECLARE": true, "SET": true, "USE": true, "WAITFOR": true,
	"BEGIN": true, "COMMIT": true, "ROLLBACK": true, "SAVE": true,
	"DBCC": true, "BACKUP": true, "RESTORE": true, "KILL": true,
	"SHUTDOWN": true, "RECONFIGURE": true, "CHECKPOINT": true,
	"DUMP": true, "LOAD": true, "SETUSER": true, "REVERT": true,
	"ADD": true, "RAISERROR": true, "PRINT": true, "READTEXT": true,
	"RECEIVE": true, "SEND": true,
	"OPEN": true, "CLOSE": true, "DEALLOCATE": true,
	"IF": true, "WHILE": true, "GOTO": true, "BREAK": true, "CONTINUE": true, "RETURN": true,
}

// refusedPhrases start a statement with a word that is fine on its own
// inside a SELECT (CASE … END, a column named Next), so they're refused
// only as the whole phrase (#262, #354).
var refusedPhrases = [][]string{
	{"NEXT", "VALUE", "FOR"}, // advances a sequence: a write
	{"ENABLE", "TRIGGER"},
	{"DISABLE", "TRIGGER"},
	{"END", "CONVERSATION"}, // Service Broker
	{"MOVE", "CONVERSATION"},
	{"GET", "CONVERSATION"}, // GET CONVERSATION GROUP locks a group
}

// phraseAt returns the refused phrase that starts at ts[i], or "".
func phraseAt(ts []token, i int) string {
next:
	for _, p := range refusedPhrases {
		if i+len(p) > len(ts) {
			continue
		}
		for j, w := range p {
			if ts[i+j].word != w {
				continue next
			}
		}
		return strings.Join(p, " ")
	}
	return ""
}

// ErrNotSelect is the error a refused statement wraps.
var ErrNotSelect = errors.New("only a single SELECT runs")

// token is one word (upper-cased) or symbol of a statement, outside its
// strings, quoted names and comments.
type token struct {
	word string // "" for a symbol
	sym  byte
}

// tokens splits a statement into words and symbols, skipping strings
// ('…', N'…'), quoted names ([…], "…") and comments (--, nested /* */).
// Words are names, keywords and @variables, upper-cased.
func tokens(sql string) ([]token, error) {
	var out []token
	for i := 0; i < len(sql); {
		c := sql[i]
		if c >= utf8.RuneSelf { // outside ASCII: a letter or digit joins a word; anything else (NBSP and other spaces) separates (#262)
			r, size := utf8.DecodeRuneInString(sql[i:])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				if !unicode.IsSpace(r) {
					out = append(out, token{sym: '?'})
				}
				i += size
				continue
			}
		}
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			i = commentEnd(sql, i) // #389: any line break ends it, so what follows is checked
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9':
			out, i = append(out, token{sym: '0'}), numberEnd(sql, i) // #389: 1e and 0x end where T-SQL ends them
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			depth := 0
			for {
				if i+1 >= len(sql) {
					return nil, errors.New("a /* comment isn't closed")
				}
				if sql[i] == '/' && sql[i+1] == '*' {
					depth++
					i += 2
				} else if sql[i] == '*' && sql[i+1] == '/' {
					depth--
					i += 2
					if depth == 0 {
						break
					}
				} else {
					i++
				}
			}
		case c == '\'':
			j, err := closeQuote(sql, i, '\'', "a string")
			if err != nil {
				return nil, err
			}
			out, i = append(out, token{sym: '\''}), j
		case c == '[':
			j, err := closeQuote(sql, i, ']', "a [name]")
			if err != nil {
				return nil, err
			}
			out, i = append(out, token{sym: '['}), j
		case c == '"':
			j, err := closeQuote(sql, i, '"', `a "name"`)
			if err != nil {
				return nil, err
			}
			out, i = append(out, token{sym: '['}), j
		case isWordStart(c):
			j := i + 1
			for j < len(sql) && isWord(sql[j]) {
				if sql[j] >= utf8.RuneSelf {
					r, size := utf8.DecodeRuneInString(sql[j:])
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
						break
					}
					j += size
					continue
				}
				j++
			}
			if (c == 'N' || c == 'n') && j == i+1 && j < len(sql) && sql[j] == '\'' {
				i = j // N'…': the string follows
				continue
			}
			out, i = append(out, token{word: strings.ToUpper(sql[i:j])}), j
		default:
			out, i = append(out, token{sym: c}), i+1
		}
	}
	return out, nil
}

// commentEnd returns where a -- comment that starts at i ends: at the first
// line break of any kind (#389). Ending early is the strict side: the text
// after it is checked, whichever break the server takes.
func commentEnd(sql string, i int) int {
	for i < len(sql) {
		switch c := sql[i]; {
		case c == '\n' || c == '\r' || c == '\v' || c == '\f':
			return i
		case c >= utf8.RuneSelf:
			r, size := utf8.DecodeRuneInString(sql[i:])
			if r == '\u0085' || r == '\u2028' || r == '\u2029' {
				return i
			}
			i += size
		default:
			i++
		}
	}
	return i
}

// numberEnd returns where a number that starts at i ends, read the way T-SQL
// reads it (#389): 0x and hex digits; or digits, a fraction and an exponent
// (e, then a sign and digits only if a digit follows). A letter after it
// starts a new word, as it does for the server: 1eDROP is 1e then DROP.
func numberEnd(sql string, i int) int {
	digits := func(j int, ok func(byte) bool) int {
		for j < len(sql) && ok(sql[j]) {
			j++
		}
		return j
	}
	dec := func(c byte) bool { return c >= '0' && c <= '9' }
	hex := func(c byte) bool { return dec(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
	if sql[i] == '0' && i+1 < len(sql) && (sql[i+1] == 'x' || sql[i+1] == 'X') {
		return digits(i+2, hex)
	}
	j := digits(i, dec)
	if j < len(sql) && sql[j] == '.' {
		j = digits(j+1, dec)
	}
	if j < len(sql) && (sql[j] == 'e' || sql[j] == 'E') {
		j++
		if j+1 < len(sql) && (sql[j] == '+' || sql[j] == '-') && dec(sql[j+1]) {
			j++
		}
		j = digits(j, dec)
	}
	return j
}

// closeQuote finds the end of a quoted run opened at i, where a doubled
// closing character (”, ]], "") is part of it; it returns the index after
// the closing character.
func closeQuote(sql string, i int, end byte, what string) (int, error) {
	for j := i + 1; j < len(sql); j++ {
		if sql[j] != end {
			continue
		}
		if j+1 < len(sql) && sql[j+1] == end {
			j++
			continue
		}
		return j + 1, nil
	}
	return 0, fmt.Errorf("%s isn't closed", what)
}

func isWordStart(c byte) bool {
	return c == '_' || c == '@' || c == '#' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= 0x80
}

func isWord(c byte) bool { return isWordStart(c) || c == '$' || c >= '0' && c <= '9' }

// Check refuses anything but a single SELECT (or WITH … SELECT): another
// statement after a ;, a statement that starts with something else, and
// any refused word outside strings, quoted names and comments (#98). It's
// a safety net that reads text; the database's permissions are the
// guarantee.
func Check(sql string) error {
	ts, err := tokens(sql)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNotSelect, err)
	}
	for len(ts) > 0 && ts[len(ts)-1].sym == ';' { // one closing ; is fine
		ts = ts[:len(ts)-1]
	}
	first := ""
	for _, t := range ts {
		if t.word != "" {
			first = t.word
			break
		}
		if t.sym != '(' {
			break
		}
	}
	switch {
	case len(ts) == 0:
		return fmt.Errorf("%w: the query is empty", ErrNotSelect)
	case first != "SELECT" && first != "WITH":
		if first == "" {
			return fmt.Errorf("%w: it doesn't start with SELECT", ErrNotSelect)
		}
		return fmt.Errorf("%w: it starts with %s", ErrNotSelect, first)
	}
	for i, t := range ts {
		switch {
		case t.sym == ';':
			return fmt.Errorf("%w: found a second statement after ;", ErrNotSelect)
		case refused[t.word]:
			return fmt.Errorf("%w: found %s", ErrNotSelect, t.word)
		}
		if p := phraseAt(ts, i); p != "" {
			return fmt.Errorf("%w: found %s", ErrNotSelect, p)
		}
	}
	return nil
}

// UsesGrain reports whether sql uses @_grain outside strings and comments:
// such a query bins time by the window's grain, so its result is a time
// series.
func UsesGrain(sql string) bool {
	ts, _ := tokens(sql)
	for _, t := range ts {
		if t.word == "@_GRAIN" {
			return true
		}
	}
	return false
}
