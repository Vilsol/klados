package celenv

import (
	"strconv"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/parser"
)

// The messages of a plugin (docs/PLUGIN_UI.md, 11.3). t(x) is a time. It is a
// message when x is a constant text that is no time, or when it has a second
// argument, for what the message leaves open:
//
//	t('title')               @kladosMessage(__strings__, 'title', null)
//	t('free', {'n': 3})      @kladosMessage(__strings__, 'free', {'n': 3})
const (
	// StringsVariable is the CEL variable that holds the messages by their key.
	StringsVariable = "__strings__"
	messageFn       = "@kladosMessage"
)

func messageMacros() []cel.Macro {
	message := func(eh parser.ExprHelper, key, args ast.Expr) (ast.Expr, *common.Error) {
		return eh.NewCall(messageFn, eh.NewIdent(StringsVariable), key, args), nil
	}
	return []cel.Macro{
		cel.GlobalMacro("t", 1, func(eh parser.ExprHelper, _ ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
			if _, ok := messageKey(args[0]); !ok {
				return nil, nil
			}
			return message(eh, args[0], eh.NewLiteral(types.NullValue))
		}),
		cel.GlobalMacro("t", 2, func(eh parser.ExprHelper, _ ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
			return message(eh, args[0], args[1])
		}),
	}
}

func messageKey(e ast.Expr) (string, bool) {
	if e.Kind() != ast.LiteralKind {
		return "", false
	}
	s, ok := e.AsLiteral().(types.String)
	return string(s), ok && s != "" && types.IsError(toTimestamp(s))
}

// MessageKeys lists the messages that an expression asks for by a constant key.
func MessageKeys(a *cel.Ast) []string {
	var out []string
	ast.PostOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() == ast.CallKind && e.AsCall().FunctionName() == messageFn {
			if key := e.AsCall().Args()[1]; key.Kind() == ast.LiteralKind {
				if s, ok := key.AsLiteral().(types.String); ok {
					out = append(out, string(s))
				}
			}
		}
	}))
	return out
}

// message is the message of key, or the key without one, with args in it: {name}
// for one of a map, {0} for one of a list, or for args itself. What is left open
// stays as it is written.
func message(table, key, args ref.Val) ref.Val {
	text, fill := messageOf(table, key, args)
	var b strings.Builder
	eachPart(text, func(literal, name string) {
		b.WriteString(literal)
		if name != "" {
			b.WriteString(fill(name))
		}
	})
	return types.String(b.String())
}

// messageBound is how long the message gets.
func messageBound(c call, _ int64) int64 {
	text, fill := messageOf(c.a, c.b, c.c)
	n := int64(0)
	eachPart(text, func(literal, name string) {
		n = plus(n, int64(len(literal)))
		if name != "" {
			n = plus(n, int64(len(fill(name))))
		}
	})
	return n
}

func messageOf(table, key, args ref.Val) (string, func(name string) string) {
	text, _ := key.(types.String)
	if m, ok := table.(traits.Mapper); ok {
		if v, ok := m.Find(key); ok {
			text, _ = v.(types.String)
		}
	}
	args = unopt(args)
	return string(text), func(name string) string {
		v := args
		switch a := args.(type) {
		case traits.Mapper:
			v, _ = a.Find(types.String(name))
		case traits.Lister:
			i, err := strconv.Atoi(name)
			if n, _ := a.Size().(types.Int); err != nil || i < 0 || i >= int(n) {
				return "{" + name + "}"
			}
			v = a.Get(types.Int(i))
		default:
			if name != "0" {
				v = nil
			}
		}
		if v = argument(v); v == nil {
			return "{" + name + "}"
		}
		return string(v.(types.String))
	}
}

// argument is a text, number or yes or no as text, nil for anything else.
func argument(v ref.Val) ref.Val {
	if v == nil {
		return nil
	}
	switch v = unopt(v); v.(type) {
	case types.String:
		return v
	case types.Int, types.Uint, types.Double, types.Bool:
		return v.ConvertToType(types.StringType)
	}
	return nil
}

// eachPart gives the literal parts of a message, each with the name in the braces
// after it.
func eachPart(text string, part func(literal, name string)) {
	from := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '{' {
			continue
		}
		// No further than a name goes: the text may be braces all along.
		end := strings.IndexByte(text[i:min(i+maxPlace+2, len(text))], '}')
		if end < 0 {
			continue
		}
		if name := text[i+1 : i+end]; isPlace(name) {
			part(text[from:i], name)
			i += end
			from = i + 1
		}
	}
	part(text[from:], "")
}

// Places lists the names in the braces of a message.
func Places(text string) []string {
	var out []string
	eachPart(text, func(_, name string) {
		if name != "" {
			out = append(out, name)
		}
	})
	return out
}

const maxPlace = 64

func isPlace(name string) bool {
	if name == "" || len(name) > maxPlace {
		return false
	}
	for _, c := range []byte(name) {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}
