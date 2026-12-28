package search

import (
	"strings"
	"unicode"
)

// maxGroupDepth caps parenthesis nesting because SQLite rejects expressions
// that overflow the FTS5 parser stack. No real search nests this deep.
const maxGroupDepth = 16

// ParseFTSQuery converts user input into a valid FTS5 boolean expression, or ""
// when the input contains nothing searchable. FTS5 rejects an empty expression,
// so callers must not pass "" to MATCH.
//
// Rules:
//   - Whitespace-separated terms → implicit AND with prefix matching (chicken broccoli → chicken* AND broccoli*)
//   - OR keyword → FTS5 OR (chicken OR beef → chicken* OR beef*)
//   - Quoted phrases → exact match ("olive oil" → "olive oil")
//   - Parentheses for grouping → balanced, then passed through to FTS5
//   - Other punctuation → word break, as in the FTS5 tokenizer (sweet-sour → sweet* AND sour*)
//   - Operators with a missing operand are dropped (mac or → mac*)
func ParseFTSQuery(q string) string {
	// stack[0] is the whole expression; each open parenthesis pushes a group.
	stack := []*group{{}}
	ignoredParens := 0

	closeGroup := func() {
		inner := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(inner.parts) > 0 {
			stack[len(stack)-1].addOperand("( " + inner.String() + " )")
		}
	}

	for _, tok := range tokenize(q) {
		cur := stack[len(stack)-1]
		upper := strings.ToUpper(tok)
		switch {
		case upper == "OR" || upper == "AND":
			cur.addOperator(upper)
		case upper == "NOT":
			// FTS5 keywords are case-sensitive, so lowercase is a plain word.
			cur.addOperand("not*")
		case tok == "(":
			if len(stack) > maxGroupDepth {
				ignoredParens++
				continue
			}
			stack = append(stack, &group{})
		case tok == ")":
			if ignoredParens > 0 {
				ignoredParens--
			} else if len(stack) > 1 {
				closeGroup()
			}
		case strings.HasPrefix(tok, `"`):
			cur.addOperand(tok)
		default:
			cur.addOperand(tok + "*")
		}
	}

	for len(stack) > 1 {
		closeGroup()
	}
	return stack[0].String()
}

// group accumulates operands, emitting an operator only once it has an operand
// on both sides.
type group struct {
	parts   []string
	pending string
}

func (g *group) addOperator(op string) {
	if len(g.parts) > 0 && g.pending == "" {
		g.pending = op
	}
}

func (g *group) addOperand(expr string) {
	if len(g.parts) > 0 {
		op := g.pending
		if op == "" {
			op = "AND"
		}
		g.parts = append(g.parts, op)
	}
	g.parts = append(g.parts, expr)
	g.pending = ""
}

func (g *group) String() string {
	return strings.Join(g.parts, " ")
}

// tokenize splits input into words, parentheses and complete quoted phrases.
// An unmatched quote is a word break, so results still appear while the user is
// partway through typing a phrase.
func tokenize(q string) []string {
	var tokens []string
	for q != "" {
		i := strings.IndexAny(q, `"()`)
		if i < 0 {
			return append(tokens, words(q)...)
		}
		tokens = append(tokens, words(q[:i])...)
		delim, rest := q[i:i+1], q[i+1:]

		if delim != `"` {
			tokens = append(tokens, delim)
		} else if phrase, after, closed := strings.Cut(rest, `"`); closed {
			if w := words(phrase); len(w) > 0 {
				tokens = append(tokens, `"`+strings.Join(w, " ")+`"`)
			}
			rest = after
		}
		q = rest
	}
	return tokens
}

// words splits s on everything the FTS5 tokenizer treats as a separator. Marks
// and non-decimal numbers are kept because it indexes "½" and decomposed accents
// as part of a word.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
}
