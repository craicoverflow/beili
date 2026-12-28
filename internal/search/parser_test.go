package search

import (
	"testing"
)

func TestParseFTSQuery(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", ""},
		{"chicken", "chicken*"},
		{"chicken broccoli", "chicken* AND broccoli*"},
		{"chicken OR beef", "chicken* OR beef*"},
		{"chicken AND broccoli", "chicken* AND broccoli*"},
		{`"olive oil"`, `"olive oil"`},
		{"(chicken OR beef) AND broccoli", "( chicken* OR beef* ) AND broccoli*"},
		// injection: raw FTS5 operators stripped from bare terms
		{"chicken*", "chicken*"},
		{"term:foo", "term* AND foo*"},
		// punctuation breaks words, the same way the FTS5 tokenizer indexed them
		{"shepherd's pie", "shepherd* AND s* AND pie*"},
		{"mac & cheese", "mac* AND cheese*"},
		{"sweet-and-sour", "sweet* AND sour*"},
		{"^mac", "mac*"},
		{"&", ""},
		{"crème brûlée", "crème* AND brûlée*"},
		{"cre\u0300me", "cre\u0300me*"},
		{"½ cup", "½* AND cup*"},
		// stray operators
		{"or", ""},
		{"mac or", "mac*"},
		{"and mac", "mac*"},
		{"mac or and cheese", "mac* OR cheese*"},
		{"(or mac) and ()", "( mac* )"},
		{"not", "not*"},
		{"mac NOT cheese", "mac* AND not* AND cheese*"},
		// quotes
		{`"mac`, "mac*"},
		{`mac "`, "mac*"},
		{`""`, ""},
		{`"&"`, ""},
		{`"shepherd's pie"`, `"shepherd s pie"`},
		{`"chicken OR beef"`, `"chicken OR beef"`},
		{`"olive oil" garlic`, `"olive oil" AND garlic*`},
		// parentheses
		{"mac (cheese)", "mac* AND ( cheese* )"},
		{"(a) (b)", "( a* ) AND ( b* )"},
		{"(mac", "( mac* )"},
		{"mac) cheese", "mac* AND cheese*"},
		{"mac ( ( ) ) cheese", "mac* AND cheese*"},
	}
	for _, tt := range tests {
		got := ParseFTSQuery(tt.input)
		if got != tt.want {
			t.Errorf("ParseFTSQuery(%q) = %q; want %q", tt.input, got, tt.want)
		}
	}
}
