package ui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// The cells of a view table come from the realtime engine as they are, and
// whoever draws them writes them as this package writes the values of a model
// (4.6.1). These are its rules, for a renderer in this process.

// CellNumber writes a number (4.3.5) in a format, "" for the one that suits it.
// A negative precision is that of the format.
func CellNumber(v any, format string, precision int) string {
	f, _ := toFloat(v)
	if format == "" {
		if format = "integer"; f != math.Trunc(f) {
			format = "decimal"
		}
	}
	if precision < 0 {
		if precision = 0; format == "decimal" {
			precision = 2
		}
	}
	return (&ev{printer: message.NewPrinter(language.English)}).formatNumber(v, format, precision)
}

// CellQuantity writes a quantity (4.3.6), and gives its amount.
func CellQuantity(v any, unit, base string) (text string, amount float64, err error) {
	q, err := readQuantity(v)
	if err != nil {
		return "", 0, err
	}
	if unit != "" && !slices.Contains(units, unit) {
		return "", 0, fmt.Errorf("%s is not a unit", unit)
	}
	return quantityText(q, unit, base), q.AsApproximateFloat64(), nil
}

// CellTime reads a time, CellDuration a duration.
func CellTime(v any) (time.Time, error)         { return readTime(v) }
func CellDuration(v any) (time.Duration, error) { return readDuration(v) }

// CellEmpty says whether a value is the empty one.
func CellEmpty(v any) bool { return isEmpty(v) }
