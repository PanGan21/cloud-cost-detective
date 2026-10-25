package ingest

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/cockroachdb/apd/v3"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// timeValue is a parsed date or date-time of a source row (section 5.1.4).
type timeValue struct {
	// instant is the start of the value in UTC.
	instant time.Time
	// date is the calendar date in the source time zone. The parser uses a
	// date with no time as it is, with no change of time zone.
	date     domain.Date
	dateOnly bool
}

// Layouts of ISO 8601 date-times. The parser always accepts a fractional
// second after the seconds.
var (
	zonedLayouts = []string{
		"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04Z07:00", "2006-01-02 15:04:05Z07:00",
		"2006-01-02T15:04:05-0700", "2006-01-02 15:04:05-0700", "2006-01-02 15:04:05-07",
	}
	localLayouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}
)

// dateParser reads date values with a strptime format, or as ISO 8601 when
// the format is empty.
type dateParser struct {
	layout   string
	dateOnly bool
}

func newDateParser(strptime string) (dateParser, error) {
	if strptime == "" {
		return dateParser{}, nil
	}
	layout, dateOnly, err := goLayout(strptime)
	if err != nil {
		return dateParser{}, err
	}
	return dateParser{layout: layout, dateOnly: dateOnly}, nil
}

func (p dateParser) parse(s string, loc *time.Location) (timeValue, bool) {
	s = strings.TrimSpace(s)
	if p.layout != "" {
		t, err := time.ParseInLocation(p.layout, s, loc)
		if err != nil {
			return timeValue{}, false
		}
		if p.dateOnly {
			return dateValue(domain.DateOf(t), loc), true
		}
		return instantValue(t, loc), true
	}
	if d, err := domain.ParseDate(s); err == nil {
		return dateValue(d, loc), true
	}
	if rest, ok := strings.CutSuffix(s, " UTC"); ok {
		s = rest + "Z"
	}
	for _, l := range zonedLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return instantValue(t, loc), true
		}
	}
	for _, l := range localLayouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return instantValue(t, loc), true
		}
	}
	return timeValue{}, false
}

func dateValue(d domain.Date, loc *time.Location) timeValue {
	return timeValue{instant: d.Midnight(loc).UTC(), date: d, dateOnly: true}
}

func instantValue(t time.Time, loc *time.Location) timeValue {
	return timeValue{instant: t.UTC(), date: domain.DateOf(t.In(loc))}
}

var strptimeDirectives = map[byte]string{
	'Y': "2006", 'y': "06", 'm': "01", 'd': "02", 'e': "_2", 'j': "002", 'b': "Jan", 'B': "January",
	'a': "Mon", 'A': "Monday", 'H': "15", 'I': "03", 'M': "04", 'S': "05", 'p': "PM", 'f': "000000",
	'z': "-0700", 'F': "2006-01-02", 'T': "15:04:05", '%': "%",
}

// goLayout changes a strptime format, for example "%d/%m/%Y", into a Go
// time layout. dateOnly is true when the format has no time of day.
func goLayout(format string) (layout string, dateOnly bool, err error) {
	var b strings.Builder
	dateOnly = true
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			b.WriteByte(format[i])
			continue
		}
		if i+1 == len(format) {
			return "", false, errors.New("the date format ends with %")
		}
		i++
		d, ok := strptimeDirectives[format[i]]
		if !ok {
			return "", false, fmt.Errorf("the date format has the unknown directive %%%c: use %%Y, %%m, %%d, %%H, %%M, %%S, and the like", format[i])
		}
		if strings.ContainsRune("HIMSpfzT", rune(format[i])) {
			dateOnly = false
		}
		b.WriteString(d)
	}
	return b.String(), dateOnly, nil
}

// maxIntegerDigits is the number of digits before the point that DECIMAL(38, 10) holds.
const maxIntegerDigits = 28

// parseAmount reads a decimal number, also in exponent form such as
// "1.5E-05", and rounds it half-even to the 10 decimal places of the
// database. It fails for text that is not a finite number and for numbers
// that are too large.
func parseAmount(s string) (domain.Decimal, bool) {
	var d apd.Decimal
	if _, _, err := d.SetString(strings.TrimSpace(s)); err != nil || d.Form != apd.Finite {
		return domain.Decimal{}, false
	}
	var q domain.Decimal
	c := apd.BaseContext.WithPrecision(1000)
	c.Rounding = apd.RoundHalfEven
	if _, err := c.Quantize(&q.Decimal, &d, -10); err != nil {
		return domain.Decimal{}, false
	}
	if q.NumDigits()-10 > maxIntegerDigits {
		return domain.Decimal{}, false
	}
	return q, true
}

// commaAmount is a number with a decimal comma, for example "5,41",
// "-1200", or "1.234,56". A thousands separator is a point, a space, or a
// no-break space, and only in strict groups of three digits. Thus "5.41"
// is not a number here and never changes its meaning.
var commaAmount = regexp.MustCompile(`^[+-]?([0-9]+|[0-9]{1,3}([. \x{00A0}][0-9]{3})+)(,[0-9]+)?$`)

// pointAmount is a plain number with a decimal point, for example "5.41".
var pointAmount = regexp.MustCompile(`^[+-]?[0-9]*\.[0-9]+$`)

// commaToPoint changes a number with a decimal comma into a number with a
// decimal point. It fails for other text.
func commaToPoint(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !commaAmount.MatchString(s) {
		return "", false
	}
	s = strings.NewReplacer(".", "", " ", "", "\u00a0", "").Replace(s)
	return strings.Replace(s, ",", ".", 1), true
}

// decimalCommaPart reports whether a number with a decimal comma has a part
// after the comma that is not exactly three digits. Only such a part shows a
// decimal comma for sure: "1,234" can also be 1234 with a thousands comma.
func decimalCommaPart(s string) bool {
	_, frac, ok := strings.Cut(s, ",")
	return ok && len(frac) != 3
}

// shares divides amount into parts in proportion to weights. It rounds each
// part half-even to 10 decimal places, and the last part takes the rest. Thus
// the sum of the parts is exactly amount.
func shares(amount domain.Decimal, weights []int64) []domain.Decimal {
	var total int64
	for _, w := range weights {
		total += w
	}
	out := make([]domain.Decimal, len(weights))
	rest := amount
	for i, w := range weights {
		if i == len(weights)-1 {
			out[i] = rest
			break
		}
		out[i] = scaled(amount, w, total)
		var r domain.Decimal
		// Both values have 10 decimal places and fit DECIMAL(38, 10), so the difference is exact.
		_, _ = apd.BaseContext.WithPrecision(100).Sub(&r.Decimal, &rest.Decimal, &out[i].Decimal)
		rest = r
	}
	return out
}

// scaled returns amount × num / den rounded half-even to 10 decimal places.
func scaled(amount domain.Decimal, num, den int64) domain.Decimal {
	coeff := new(big.Int).Set(amount.Coeff.MathBigInt())
	if amount.Negative {
		coeff.Neg(coeff)
	}
	// amount has the exponent -10, so coeff × num / den is the result in units of 1e-10.
	r := new(big.Rat).SetFrac(new(big.Int).Mul(coeff, big.NewInt(num)), big.NewInt(den))
	q, m := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	twice := new(big.Int).Lsh(new(big.Int).Abs(m), 1)
	if c := twice.Cmp(r.Denom()); c > 0 || (c == 0 && q.Bit(0) == 1) {
		if r.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	var d domain.Decimal
	d.Coeff.SetMathBigInt(new(big.Int).Abs(q))
	d.Exponent = -10
	d.Negative = q.Sign() < 0
	return d
}
