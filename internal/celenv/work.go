package celenv

import (
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

// The work of every function (see meter.go). A function that is not in works
// keeps the environment from being built (checkWorks), and a bound that is
// too low for what a function allocates fails
// TestEveryFunctionAllocatesWithinItsWork.

const (
	// MaxRange is the longest list lists.range builds. No limit of section
	// 5.6 lets an expression use more elements of a range.
	MaxRange = ListCostLimit
	// MaxStringBytes is the longest string one call of a growing string
	// function builds (replace, join, format, strings.quote, regex.replace,
	// base64.encode). The longest string a model may carry is 1 MiB (code).
	MaxStringBytes = 1 << 20
)

// work bounds what a call does. Beside it, every call is charged the length
// of its string arguments.
type work struct {
	// free: a call takes a fixed, short time whatever its arguments.
	free bool
	// args are the argument types of, grows and run read, as in argTypes.
	args string
	// small tells, without the meter, that a call with short strings does
	// next to nothing.
	small func(c call) bool
	// of is the work of the call. It may stop counting past limit, and must
	// not do more than about limit units of work itself.
	of func(c call, limit int64) int64
	// grows is the most bytes the string the call builds can have.
	grows func(c call, limit int64) int64
	// run is the implementation, charging as it goes; nil from it means the
	// original implementation has the answer.
	run   func(m *meter, c call, cache *regexCache) ref.Val
	regex bool
}

// saturate is a*b, or the largest int64.
func saturate(a, b int64) int64 {
	hi, lo := bits.Mul64(uint64(max(a, 0)), uint64(max(b, 0)))
	if hi != 0 || lo > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(lo)
}

func plus(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func sizeOfList(v ref.Val) int64 {
	if s, ok := v.(traits.Sizer); ok {
		if n, ok := s.Size().(types.Int); ok {
			return int64(n)
		}
	}
	return 0
}

// perByte is work in proportion to the string arguments.
func perByte(factor int64) func(call, int64) int64 {
	return func(c call, _ int64) int64 { return saturate(c.bytes(), factor) }
}

// perItem is work in proportion to the length of the first argument.
func perItem(factor int64) func(call, int64) int64 {
	return func(c call, _ int64) int64 { return saturate(sizeOfList(c.a), factor) }
}

func constant(n int64) func(call, int64) int64 {
	return func(call, int64) int64 { return n }
}

// expanded is work in proportion to everything the arguments hold.
func expanded(factor int64) func(call, int64) int64 {
	return func(c call, limit int64) int64 {
		total := int64(0)
		for i, v := range [4]ref.Val{c.a, c.b, c.c, c.d} {
			if i < c.n {
				total = plus(total, walkWork(v, factor, limit))
			}
		}
		return total
	}
}

// walkWork is factor times the expanded size of v; more than limit when it
// nests too deeply to be walked.
func walkWork(v ref.Val, factor, limit int64) int64 {
	n, err := measure(v, limit/factor+1)
	if err != nil {
		return math.MaxInt64
	}
	return saturate(n, factor)
}

// mapWork is the work of asMap: a map an expression built is converted.
func mapWork(v ref.Val, limit int64) int64 {
	if v = unopt(v); isScalar(v) || fromInput(v) {
		return 0
	}
	return walkWork(v, 8, limit)
}

// conditionWork is the work of looking through the conditions of an object,
// a status or a conditions list.
func conditionWork(c call, limit int64) int64 {
	n := mapWork(c.a, limit)
	if c.n > 1 {
		n = plus(n, mapWork(c.b, limit))
	}
	if n > limit {
		return n
	}
	return plus(n, 1000+saturate(64, int64(conditionCount(c.a))))
}

// conditionCount is how many conditions conditionsOf finds in an input
// object; the ones an expression built are in mapWork.
func conditionCount(v ref.Val) int {
	switch t := unopt(v).Value().(type) {
	case []any:
		return len(t)
	case map[string]any:
		if status, ok := t["status"].(map[string]any); ok {
			t = status
		}
		l, _ := t["conditions"].([]any)
		return len(l)
	}
	return 0
}

func ownerWork(c call, limit int64) int64 {
	n := mapWork(c.a, limit)
	if m, ok := c.a.Value().(map[string]any); ok {
		refs, _ := m["ownerReferences"].([]any)
		n += 500 + 32*int64(len(refs))
	}
	return n
}

func bothContainers(c call) bool {
	return !isScalar(c.a) && !isScalar(c.b)
}

// equalWork: two values are compared part by part until one ends.
func equalWork(c call, limit int64) int64 {
	return saturate(4, min(measureCompared(c.a, limit), measureCompared(c.b, limit)))
}

// largest is the work of comparing the two largest items of a list with
// another value: what comparing items of one list with each other handles at
// a time is the second.
func largest(l traits.Lister, limit int64) (first, second int64) {
	n, _ := l.Size().(types.Int)
	left := limit
	for i := types.Int(0); i < n; i++ {
		s := measureCompared(l.Get(i), left)
		if s > left {
			return math.MaxInt64, math.MaxInt64
		}
		left -= s
		if s > first {
			first, second = s, first
		} else if s > second {
			second = s
		}
	}
	return first, second
}

// itemWork is the work of reading one item of a list.
const itemWork = 48

func inWork(c call, limit int64) int64 {
	if _, ok := c.b.(traits.Lister); !ok {
		return 0
	}
	n := sizeOfList(c.b)
	return saturate(n, plus(itemWork, measureCompared(c.a, limit)))
}

func setsWork(times int64) func(call, int64) int64 {
	return func(c call, limit int64) int64 {
		a, b := c.a.(traits.Lister), c.b.(traits.Lister)
		x, _ := largest(a, limit)
		y, _ := largest(b, limit)
		n := saturate(sizeOfList(a), sizeOfList(b))
		return saturate(times, saturate(n, plus(itemWork, min(x, y))))
	}
}

func distinctWork(c call, limit int64) int64 {
	n := sizeOfList(c.a)
	_, size := largest(c.a.(traits.Lister), limit)
	return plus(saturate(n, itemWork), saturate(saturate(n, n)/2, size))
}

func sortWork(c call, limit int64) int64 {
	keys := c.a
	if c.n > 1 {
		keys = c.b
	}
	n := sizeOfList(keys)
	_, size := largest(keys.(traits.Lister), limit)
	return plus(saturate(n+sizeOfList(c.a), 64), saturate(saturate(n, int64(bits.Len64(uint64(n)))), plus(itemWork, size)))
}

// flattenWork counts the items flatten copies: those of every list down to
// depth, once for each level above them.
func flattenWork(c call, limit int64) int64 {
	depth := int64(1)
	if c.n > 1 {
		depth = int64(c.b.(types.Int))
	}
	total := int64(0)
	var walk func(l traits.Lister, level, depth int64)
	walk = func(l traits.Lister, level, depth int64) {
		total = plus(total, saturate(sizeOfList(l), 32*level)+32)
		if depth <= 0 || total > limit || level > MaxValueDepth {
			if level > MaxValueDepth {
				total = math.MaxInt64
			}
			return
		}
		n := types.Int(sizeOfList(l))
		for i := types.Int(0); i < n && total <= limit; i++ {
			if sub, ok := l.Get(i).(traits.Lister); ok {
				walk(sub, level+1, depth-1)
			}
		}
	}
	walk(c.a.(traits.Lister), 1, depth)
	return total
}

// indexOfWork: cel-go tries every position, character by character.
func indexOfWork(c call, _ int64) int64 {
	n, m := length(c.a), length(c.b)
	return plus(16*(n+m), saturate(max(0, n-m)+1, m))
}

func splitWork(c call, _ int64) int64 {
	s, sep := string(c.a.(types.String)), string(c.b.(types.String))
	if c.n > 2 {
		// Go makes room for as many parts as it is asked for.
		parts := int64(len(s)) + 1
		if n, ok := c.c.(types.Int); ok && n >= 0 {
			parts = min(parts, int64(n))
		}
		return parts * 32
	}
	if sep == "" {
		return int64(utf8.RuneCountInString(s)) * 32
	}
	return (int64(strings.Count(s, sep)) + 1) * 32
}

func strArg(v ref.Val) string {
	s, _ := v.(types.String)
	return string(s)
}

func replaceBound(c call, _ int64) int64 {
	s, old, repl := strArg(c.a), strArg(c.b), strArg(c.c)
	var count int64
	if old == "" {
		count = int64(utf8.RuneCountInString(s)) + 1
	} else {
		count = int64(strings.Count(s, old))
	}
	if n, ok := c.d.(types.Int); ok && n >= 0 && int64(n) < count {
		count = int64(n)
	}
	return plus(int64(len(s)), saturate(count, max(0, int64(len(repl)-len(old)))))
}

func joinBound(c call, limit int64) int64 {
	l := c.a.(traits.Lister)
	n, _ := l.Size().(types.Int)
	total := saturate(length(c.b), max(0, int64(n)-1))
	for i := types.Int(0); i < n && total <= limit; i++ {
		total = plus(total, length(l.Get(i)))
	}
	return total
}

var precision = regexp.MustCompile(`%[^a-zA-Z%]*\.([0-9]+)`)

func formatBound(c call, limit int64) int64 {
	f := strArg(c.a)
	total := int64(len(f))
	for _, m := range precision.FindAllStringSubmatch(f, -1) {
		if len(m[1]) > 9 {
			return math.MaxInt64
		}
		p, _ := strconv.ParseInt(m[1], 10, 64)
		total += p
	}
	// A value is written in a few bytes more than its size counts for it;
	// bytes as two hexadecimal digits each.
	return plus(total, walkWork(c.b, 4, limit))
}

func quoteBound(c call, _ int64) int64 {
	total := int64(2)
	for _, r := range strArg(c.a) {
		switch {
		case r == utf8.RuneError, r == '"' || r == '\\' || r < 0x20 || r == 0x7f:
			total += 6
		case unicode.IsPrint(r):
			total += int64(utf8.RuneLen(r))
		default:
			total += 10
		}
	}
	return total
}

func tooLong(fn string, n int64) error {
	return fmt.Errorf("%s: the result would be %d bytes, more than %d", fn, n, MaxStringBytes)
}

// addLists concatenates two lists. cel-go keeps the two and looks in both,
// so the size of a list added to itself n times takes 2^n steps to tell.
func addLists(m *meter, c call, _ *regexCache) ref.Val {
	a, ok := c.a.(traits.Lister)
	b, ok2 := c.b.(traits.Lister)
	if !ok || !ok2 {
		return nil
	}
	if acc, ok := a.(traits.MutableLister); ok {
		// What a comprehension builds.
		if n := sizeOfList(b); n > 1 {
			m.charge(n*nodeWork, "_+_")
		}
		return acc.Add(b)
	}
	na, nb := sizeOfList(a), sizeOfList(b)
	switch {
	case na == 0:
		return b
	case nb == 0:
		return a
	}
	m.charge((na+nb)*nodeWork, "_+_")
	out := make([]ref.Val, 0, na+nb)
	for _, l := range []traits.Lister{a, b} {
		for i, n := types.Int(0), types.Int(sizeOfList(l)); i < n; i++ {
			out = append(out, l.Get(i))
		}
	}
	return types.NewRefValList(types.DefaultTypeAdapter, out)
}

// joinsStrings and unwrapsOptionals refuse an item that does not belong in
// the list by its type; cel-go writes the item into the message (see
// optionalFn). A scalar is left to cel-go's own message.
func joinsStrings(_ *meter, c call, _ *regexCache) ref.Val {
	return everyItem(c.a, func(v ref.Val) ref.Val {
		if isScalar(v) {
			return nil
		}
		return errorf("join: invalid input: a %s", v.Type().TypeName())
	})
}

func unwrapsOptionals(_ *meter, c call, _ *regexCache) ref.Val {
	return everyItem(c.a, func(v ref.Val) ref.Val {
		if _, ok := v.(*types.Optional); ok || isScalar(v) {
			return nil
		}
		return errorf("a %s is not optional", v.Type().TypeName())
	})
}

// everyItem is the first error check gives for an item, up to the first
// item cel-go would refuse.
func everyItem(l ref.Val, check func(ref.Val) ref.Val) ref.Val {
	list := l.(traits.Lister)
	for i, n := types.Int(0), types.Int(sizeOfList(l)); i < n; i++ {
		if err := check(list.Get(i)); err != nil {
			return err
		}
	}
	return nil
}

// runRange refuses a range longer than MaxRange before building it.
func runRange(m *meter, c call, _ *regexCache) ref.Val {
	n := int64(c.a.(types.Int))
	if n > MaxRange {
		return errorf("lists.range: %d is more than %d items", n, MaxRange)
	}
	n = max(0, n)
	m.charge(n*nodeWork, "lists.range")
	out := make([]ref.Val, n)
	for i := range out {
		out[i] = types.Int(i)
	}
	return types.DefaultTypeAdapter.NativeToValue(out)
}

// boundedQuantity refuses, before Kubernetes' parser sees it, a quantity
// that parser takes hours for.
func boundedQuantity(refused func(error) ref.Val) func(*meter, call, *regexCache) ref.Val {
	return func(_ *meter, c call, _ *regexCache) ref.Val {
		if err := checkQuantity(string(c.a.(types.String))); err != nil {
			return refused(err)
		}
		return nil
	}
}

func groupWork(c call, limit int64) int64 {
	l := c.a.(traits.Lister)
	n := sizeOfList(l)
	total := saturate(n, 100)
	for i := types.Int(0); i < types.Int(n) && total <= limit; i++ {
		k := l.Get(i)
		if pair, ok := k.(traits.Lister); ok && sizeOfList(pair) == 2 {
			k = pair.Get(types.Int(0))
		}
		total = plus(total, 2*length(unopt(k)))
	}
	return total
}

func selectorWork(v ref.Val, limit int64) int64 {
	v = unopt(v)
	if n := length(v); n > 0 {
		return saturate(n+20, 100)
	}
	// Every key and value is validated by a regular expression.
	return plus(2000, walkWork(v, 40, limit))
}

var (
	free     = work{free: true}
	strs     = work{}
	copied   = work{of: perByte(2)}
	runes    = work{of: perByte(12)}
	opaque   = work{of: expanded(8)}
	accessor = work{of: func(c call, _ int64) int64 {
		if c.n > 1 && length(c.b) > 0 {
			// A time zone by name is read from the zone database.
			return 150_000
		}
		return 0
	}}
)

// works bounds every function of the environment by name.
var works = map[string]work{
	// Operators.
	"!_": free, "-_": free, "_%_": free, "_&&_": free, "_||_": free, "_*_": free, "_-_": free, "_/_": free,
	"_?_:_": free, "_?._": free, "_[?_]": free, "_[_]": free, "@not_strictly_false": free, "__not_strictly_false__": free,
	"_<_": strs, "_<=_": strs, "_>_": strs, "_>=_": strs,
	"_+_": {small: func(c call) bool { _, list := c.a.(traits.Lister); return !list }, of: func(c call, _ int64) int64 {
		return 2 * c.bytes()
	}, run: addLists},
	"_==_": {small: func(c call) bool { return !bothContainers(c) }, of: func(c call, limit int64) int64 {
		if !bothContainers(c) {
			return 0
		}
		return equalWork(c, limit)
	}},
	"_!=_": {small: func(c call) bool { return !bothContainers(c) }, of: func(c call, limit int64) int64 {
		if !bothContainers(c) {
			return 0
		}
		return equalWork(c, limit)
	}},
	"_in_": {of: inWork}, "@in": {of: inWork}, "in": {of: inWork},
	// @ordered is planned as orderedEval, which charges the sort.
	orderedFn: free,
	// @optional and @key are planned as checkedEval.
	optionalFn: free, keyFn: free,
	// cel.@block is made by an optimizer that is not used.
	"cel.@block": free,
	"cel.@mapInsert": {small: func(c call) bool {
		_, mutable := c.a.(traits.MutableMapper)
		return mutable && c.n == 3
	}, of: func(c call, _ int64) int64 {
		n := saturate(sizeOfList(c.b), 100)
		if _, ok := c.a.(traits.MutableMapper); !ok {
			n = plus(n, saturate(sizeOfList(c.a), 100))
		}
		return n
	}},

	// Conversions and values.
	"bool": strs, "double": strs, "duration": strs, "dyn": free, "int": strs, "timestamp": strs, "type": free, "uint": strs,
	"bytes": copied, "string": {of: perByte(2)}, "size": strs,
	"hasValue": free, "optional.none": free, "optional.of": free, "optional.ofNonZeroValue": free, "or": free, "orValue": free, "value": free,
	"optional.unwrap": {args: "l", of: perItem(itemWork), run: unwrapsOptionals}, "unwrapOpt": {args: "l", of: perItem(itemWork), run: unwrapsOptionals},
	"getDate": accessor, "getDayOfMonth": accessor, "getDayOfWeek": accessor, "getDayOfYear": accessor, "getFullYear": accessor,
	"getHours": accessor, "getMilliseconds": accessor, "getMinutes": accessor, "getMonth": accessor, "getSeconds": accessor,

	// Strings.
	"contains": strs, "endsWith": strs, "startsWith": strs, "trim": strs,
	"charAt": runes, "lowerAscii": runes, "upperAscii": runes, "substring": runes,
	"reverse": {of: func(c call, _ int64) int64 { return plus(saturate(c.bytes(), 12), saturate(listOnly(c.a), 32)) }},
	"indexOf": {of: indexOfWork}, "lastIndexOf": {of: indexOfWork},
	"split":         {args: "ss", of: splitWork},
	"replace":       {args: "sss", grows: replaceBound},
	"join":          {args: "l", of: perItem(itemWork), grows: joinBound, run: joinsStrings},
	"format":        {args: "sl", of: func(c call, limit int64) int64 { return walkWork(c.b, 8, limit) }, grows: formatBound},
	"strings.quote": {args: "s", grows: quoteBound},
	"base64.encode": {args: "b", grows: func(c call, _ int64) int64 { return 4 * ((length(c.a) + 2) / 3) }},
	"base64.decode": copied,
	"matches":       {args: "ss", regex: true, run: runMatches},
	"regex.extract": {args: "ss", regex: true, run: runExtract}, "regex.extractAll": {args: "ss", regex: true, run: runExtractAll},
	"regex.replace": {args: "sssi", regex: true, run: runRegexReplace},

	// Lists and sets.
	"first": free, "last": free,
	"distinct":              {args: "l", of: distinctWork},
	"flatten":               {args: "li", of: flattenWork},
	"lists.range":           {args: "i", run: runRange},
	"slice":                 {of: perItem(itemWork)},
	"sort":                  {args: "l", of: sortWork},
	"@sortByAssociatedKeys": {args: "ll", of: sortWork},
	"sets.contains":         {args: "ll", of: setsWork(1)}, "sets.intersects": {args: "ll", of: setsWork(1)}, "sets.equivalent": {args: "ll", of: setsWork(2)},

	// Numbers.
	"math.@max": {of: func(c call, _ int64) int64 { return 32 * listOnly(c.a) }}, "math.@min": {of: func(c call, _ int64) int64 { return 32 * listOnly(c.a) }},
	"math.abs": free, "math.bitAnd": free, "math.bitNot": free, "math.bitOr": free, "math.bitShiftLeft": free, "math.bitShiftRight": free, "math.bitXor": free,
	"math.ceil": free, "math.floor": free, "math.isFinite": free, "math.isInf": free, "math.isNaN": free, "math.round": free, "math.sign": free, "math.sqrt": free, "math.trunc": free,

	// Kubernetes quantities, URLs, formats and versions. A quantity value is
	// within checkQuantity, so arithmetic on it is short.
	"quantity":   {args: "s", run: boundedQuantity(func(err error) ref.Val { return errorf("quantity: %v", err) })},
	"isQuantity": {args: "s", run: boundedQuantity(func(error) ref.Val { return types.False })},
	"add":        {of: constant(500)}, "sub": {of: constant(500)}, "asApproximateFloat": {of: constant(500)}, "asInteger": {of: constant(500)},
	"isInteger": {of: constant(500)}, "sign": {of: constant(500)},
	"compareTo": opaque, "isGreaterThan": opaque, "isLessThan": opaque,
	"url": {of: perByte(16)}, "isURL": {of: perByte(16)},
	"getEscapedPath": opaque, "getHost": opaque, "getHostname": opaque, "getPort": opaque, "getScheme": opaque,
	"getQuery": {of: expanded(64)},
	"semver":   {of: perByte(32)}, "isSemver": {of: perByte(32)}, "major": free, "minor": free, "patch": free,
	"format.byte": free, "format.date": free, "format.datetime": free, "format.dns1035Label": free, "format.dns1035LabelPrefix": free,
	"format.dns1123Label": free, "format.dns1123LabelPrefix": free, "format.dns1123Subdomain": free, "format.dns1123SubdomainPrefix": free,
	"format.labelValue": free, "format.named": strs, "format.qualifiedName": free, "format.uri": free, "format.uuid": free,
	"validate": {of: perByte(32)},

	// The klados helpers.
	"controllerRef": {of: ownerWork}, "health": {of: conditionWork},
	"condition": {of: conditionWork}, "conditionStatus": {of: conditionWork}, "conditionTone": {of: conditionWork}, "isTrue": {of: conditionWork}, "readiness": {of: conditionWork},
	"toneOf": {of: func(c call, limit int64) int64 { return plus(2*c.bytes(), mapWork(c.a, limit)) }},
	"toTime": strs, "t": strs, "fraction": strs, "formatDuration": free,
	"cores": strs, "byteCount": strs, "ratio": strs, "percent": strs, "formatQuantity": strs, "humanize": free,
	"plural": copied, "truncate": runes,
	"ref":             copied,
	"refOf":           {of: func(c call, limit int64) int64 { return plus(500, mapWork(c.a, limit)) }, grows: refOfBound},
	"selectorString":  {of: func(c call, limit int64) int64 { return selectorWork(c.a, limit) }},
	"matchesSelector": {of: func(c call, limit int64) int64 { return plus(selectorWork(c.b, limit), walkWork(c.a, 8, limit)) }},
	"parseImage":      {of: perByte(8)},
	"fromJson":        {of: perByte(32)},
	"fromYaml":        {of: perByte(100)},
	"toJson":          {of: expanded(8)},
	"toYaml":          {of: expanded(30)},
	"dig":             {of: func(c call, limit int64) int64 { return plus(16*length(c.b), mapWork(c.a, limit)) }},
	countByFn:         {args: "l", of: groupWork},
	groupByFn:         {args: "l", of: groupWork},
	sumByFn:           {args: "l", of: perItem(itemWork)},
}

func listOnly(v ref.Val) int64 {
	if l, ok := v.(traits.Lister); ok {
		return sizeOfList(l)
	}
	return 0
}

// refOfBound: the reference's kind and name are read from the object.
func refOfBound(c call, _ int64) int64 {
	m, _ := unopt(c.a).Value().(map[string]any)
	n := 0
	for _, k := range []string{"kind", "name", "namespace", "apiVersion", "group", "apiGroup"} {
		n += len(str0(m, k))
	}
	return int64(2 * n)
}

// workLib installs the metering of calls and the environment's cost
// estimator, once, in the core layer, which the full layer extends.
type workLib struct{ impls implementations }

func (workLib) LibraryName() string { return "klados.work" }

func (workLib) CompileOptions() []cel.EnvOption { return nil }

func (l workLib) ProgramOptions() []cel.ProgramOption {
	return []cel.ProgramOption{cel.CostTracking(costs()), cel.CustomDecorator(meterCalls(l.impls))}
}
