package cognitive

import (
	"go/ast"
)

type Directive struct {
	Ignore bool
}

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
