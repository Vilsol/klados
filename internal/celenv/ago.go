package celenv

import (
	"fmt"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/parser"
)

// time(x) is how long ago x was, or how long it is until then, as prose has it:
//
//	time(status.expiration)  @kladosAgo(status.expiration, __now__)
const (
	// NowVariable is the CEL variable that holds the time of an evaluation. Who
	// binds it evaluates again as time passes, at least every minute.
	NowVariable = "__now__"
	agoFn       = "@kladosAgo"
)

func agoMacro() cel.Macro {
	return cel.GlobalMacro("time", 1, func(eh parser.ExprHelper, _ ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
		return eh.NewCall(agoFn, args[0], eh.NewIdent(NowVariable)), nil
	})
}

// ago is empty for a time that is not known, as a time value is.
func ago(at, now ref.Val) ref.Val {
	t, absent, ok := readTime(at)
	n, _, _ := readTime(now)
	switch {
	case absent:
		return types.String("")
	case !ok:
		return errorf("time: cannot read %s as a timestamp", describe(at))
	}
	return types.String(Ago(t, n))
}

// Ago is t as prose has it at now, in minutes at the finest.
func Ago(t, now time.Time) string {
	d := now.Sub(t)
	past := d >= 0
	if !past {
		d = -d
	}
	const day = 24 * time.Hour
	n, unit := d/time.Minute, "minute"
	switch {
	case d < time.Minute && past:
		return "just now"
	case d < time.Minute:
		return "in less than a minute"
	case d >= 2*365*day:
		n, unit = d/(365*day), "year"
	case d >= 60*day:
		n, unit = d/(30*day), "month"
	case d >= 2*day:
		n, unit = d/day, "day"
	case d >= time.Hour:
		n, unit = d/time.Hour, "hour"
	}
	if n != 1 {
		unit += "s"
	}
	if past {
		return fmt.Sprintf("%d %s ago", n, unit)
	}
	return fmt.Sprintf("in %d %s", n, unit)
}
