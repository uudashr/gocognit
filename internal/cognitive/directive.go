package cognitive

import (
	"go/ast"
)

// Directive is the parsed form of the directives a function declaration may
// carry.
type Directive struct {
	Ignore bool
}

// ParseDirective reads the //gocognit:ignore directive out of doc.
func ParseDirective(doc *ast.CommentGroup) Directive {
	if doc == nil {
		return Directive{}
	}

	for _, c := range doc.List {
		if c.Text == "//gocognit:ignore" {
			return Directive{Ignore: true}
		}
	}

	return Directive{}
}
