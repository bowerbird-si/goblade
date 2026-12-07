//go:build !goblade_no_format

package eval

import (
	"github.com/bowerbird-si/goblade/internal/value"
	"math"

	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/number"
)

func numberHelpers() Namespace {
	r := formatRegistry{}
	add := r.add
	for name, fn := range map[string]func(format.PhpNumber, ...number.Option) string{
		"format": number.Format, "percentage": number.Percentage, "fileSize": number.FileSize,
		"abbreviate": number.Abbreviate, "forHumans": number.ForHumans,
	} {
		add(name, func(c *formatCall, n format.PhpNumber, precision ...int64) (string, error) {
			opts, err := numberOptions(c, precision)
			if err != nil {
				return "", err
			}
			return fn(n, opts...), nil
		}, 1, 3, checked)
	}
	add("currency", func(c *formatCall, n format.PhpNumber, code string, precision ...int64) (string, bool, error) {
		opts, err := numberOptions(c, precision)
		if err != nil {
			return "", false, err
		}
		s, ok := number.Currency(n, code, opts...)
		return s, ok, nil
	}, 2, 4, checked)
	add("ordinal", number.Ordinal, 1, 1, checked)
	add("spell", func(n format.PhpNumber, bounds ...int64) (string, error) {
		var opts []number.Option
		if len(bounds) > 0 {
			opts = append(opts, number.WithAfter(bounds[0]))
		}
		if len(bounds) > 1 {
			opts = append(opts, number.WithUntil(bounds[1]))
		}
		return number.Spell(n, opts...)
	}, 1, 3, checked)
	add("spellOrdinal", number.SpellOrdinal, 1, 1, checked)
	add("clamp", number.Clamp, 3, 3, checked)
	add("trim", number.Trim, 1, 1, checked)
	add("pairs", numberPairs, 2, 4, checked)
	add("parseInt", number.ParseInt, 1, 1, checked)
	add("parseFloat", number.ParseFloat, 1, 1, checked)
	add("localized", func(c *formatCall, style string, n format.PhpNumber, locale, currency string, min, max value.Value) (any, error) {
		l, err := number.NewLocale(locale, number.ICU76)
		if err != nil {
			return nil, err
		}
		var precision []int64
		for i, v := range []value.Value{min, max} {
			if v.IsNil() {
				continue
			}
			x, err := c.argument(v, int64Type)
			if err != nil {
				return nil, err
			}
			if i == 1 && len(precision) == 0 {
				precision = append(precision, 0)
			}
			precision = append(precision, x.Int())
		}
		o, err := numberOptions(c, precision)
		if err != nil {
			return nil, err
		}
		switch style {
		case "decimal":
			return l.Format(n, o...), nil
		case "percentage":
			return l.Percentage(n, o...), nil
		case "currency":
			s, ok := l.Currency(n, currency, o...)
			if !ok {
				return false, nil
			}
			return s, nil
		}
		return nil, badFormat("unknown localized number style")
	}, 6, 6, checked)
	add("parse", func(s string, kind int) (format.PhpNumber, bool) {
		l, _ := number.NewLocale("en", number.ICU76)
		switch kind {
		case 1:
			return l.Parse(s, number.ParseInt32)
		case 2:
			return l.Parse(s, number.ParseInt64)
		default:
			return l.Parse(s)
		}
	}, 2, 2, checked)
	return Namespace(r)
}

func numberOptions(c *formatCall, precision []int64) ([]number.Option, error) {
	if len(precision) == 0 {
		return nil, nil
	}
	digits := optional(precision, 1, precision[0])
	if digits > int64(math.MaxInt) {
		return nil, formattingLimit("number precision")
	}
	if err := c.headroom(int(max(0, digits)), 1); err != nil {
		return nil, err
	}
	if len(precision) > 1 {
		return []number.Option{number.WithMaxPrecision(digits)}, nil
	}
	return []number.Option{number.WithPrecision(digits)}, nil
}

func numberPairs(c *formatCall, to, by format.PhpNumber, options ...format.PhpNumber) ([][]any, error) {
	l := c.limits()
	l.MaxCollectionItems /= 3 // one outer slot and two endpoints per row
	opts := []number.Option{number.WithLimits(l)}
	if len(options) > 0 {
		opts = append(opts, number.WithStart(options[0]))
	}
	if len(options) > 1 {
		opts = append(opts, number.WithOffset(options[1]))
	}
	pairs, err := number.Pairs(to, by, opts...)
	if err != nil {
		return nil, err
	}
	n := 3 * len(pairs)
	if err := c.b.ChargeWork(n); err != nil {
		return nil, err
	}
	if err := c.b.ChargeExpansion(n); err != nil {
		return nil, err
	}
	out := make([][]any, len(pairs))
	for i, pair := range pairs {
		out[i] = []any{plainNumber(pair[0]), plainNumber(pair[1])}
	}
	return out, nil
}

func plainNumber(n format.PhpNumber) any {
	if n.IsInt() {
		return n.Int64()
	}
	return n.Float64()
}
