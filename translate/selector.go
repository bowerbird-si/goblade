package translate

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strings"

	format "github.com/bowerbird-si/laravel-go-format"
	"github.com/bowerbird-si/laravel-go-format/php"
)

const trimBytes = " \t\n\r\x00\x0b"

var conditionPrefix = regexp.MustCompile(`^[{\[]([-?0-9*,.]*)[}\]]`)

// Choose applies Laravel's MessageSelector rules, e.g. Choose("one|many", 2, "en")
// returns "many". Explicit conditions take precedence over a locale's plural rule.
func Choose(line string, number any, locale string) (string, error) {
	n, err := countNumber(number)
	if err != nil {
		return "", err
	}
	return choose(line, n, locale), nil
}

func countNumber(v any) (format.PhpNumber, error) {
	if n, ok := v.(format.PhpNumber); ok {
		return n, nil
	}
	if a, ok := v.(interface{ Len() int }); ok {
		return format.Int(int64(a.Len())), nil
	}
	if a, ok := v.(json.Number); ok {
		v = string(a)
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Map, reflect.Slice, reflect.Array:
		return format.Int(int64(r.Len())), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return format.Int(r.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return format.Uint64(r.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return format.Float(r.Float()), nil
	case reflect.String:
		if n, ok := format.FromNumericString(r.String()); ok {
			return n, nil
		}
	}
	return format.PhpNumber{}, fmt.Errorf("translation count must be numeric or countable")
}

func choose(line string, n format.PhpNumber, locale string) string {
	index := pluralIndex(locale, abs(n))
	first, selected := "", ""
	picked := false
	i := 0
	for part := range strings.SplitSeq(line, "|") {
		if m := conditionPrefix.FindStringSubmatchIndex(part); m != nil {
			condition := part[m[2]:m[3]]
			part = part[m[1]:]
			if matches(n, condition) {
				return strings.Trim(part, trimBytes)
			}
		}
		if i == 0 {
			first = part
		}
		if i == index {
			selected, picked = part, true
		}
		i++
	}
	if picked {
		return selected
	}
	return first
}

func matches(n format.PhpNumber, condition string) bool {
	if math.IsNaN(n.Float64()) {
		return false
	}
	if from, to, ok := strings.Cut(condition, ","); ok {
		return to == "*" && compare(n, from) >= 0 ||
			from == "*" && compare(n, to) <= 0 ||
			compare(n, from) >= 0 && compare(n, to) <= 0
	}
	return compare(n, condition) == 0
}

// PHP compares numbers to a non-numeric bound as strings, not as if the
// bound were zero. Integer-to-integer comparisons must not round to float64.
func compare(n format.PhpNumber, bound string) int {
	b, ok := format.FromNumericString(bound)
	if !ok {
		return strings.Compare(php.Echo(n), bound)
	}
	if n.IsInt() && b.IsInt() {
		switch {
		case n.Int64() < b.Int64():
			return -1
		case n.Int64() > b.Int64():
			return 1
		default:
			return 0
		}
	}
	switch a, b := n.Float64(), b.Float64(); {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func abs(n format.PhpNumber) format.PhpNumber {
	if n.IsInt() && n.Int64() != math.MinInt64 {
		if n.Int64() < 0 {
			return format.Int(-n.Int64())
		}
		return n
	}
	return format.Float(math.Abs(n.Float64()))
}

// pluralIndex follows Laravel 13.39's exact locale table. The plural rules
// derive from the Zend Framework (2010-09-25), under the New BSD license.
func pluralIndex(locale string, n format.PhpNumber) int {
	v := n.Float64()
	i := php.Intval(n)
	d, h := i%10, i%100
	switch locale {
	case "az", "az_AZ", "bo", "bo_CN", "bo_IN", "dz", "dz_BT", "id",
		"id_ID", "ja", "ja_JP", "jv", "ka", "ka_GE", "km", "km_KH",
		"kn", "kn_IN", "ko", "ko_KR", "ms", "ms_MY", "th", "th_TH",
		"tr", "tr_CY", "tr_TR", "vi", "vi_VN", "zh", "zh_CN", "zh_HK",
		"zh_SG", "zh_TW":
		return 0
	case "af", "af_ZA", "bn", "bn_BD", "bn_IN", "bg", "bg_BG", "ca",
		"ca_AD", "ca_ES", "ca_FR", "ca_IT", "da", "da_DK", "de", "de_AT",
		"de_BE", "de_CH", "de_DE", "de_LI", "de_LU", "el", "el_CY", "el_GR",
		"en", "en_AG", "en_AU", "en_BW", "en_CA", "en_DK", "en_GB", "en_HK",
		"en_IE", "en_IN", "en_NG", "en_NZ", "en_PH", "en_SG", "en_US", "en_ZA",
		"en_ZM", "en_ZW", "eo", "eo_US", "es", "es_AR", "es_BO", "es_CL",
		"es_CO", "es_CR", "es_CU", "es_DO", "es_EC", "es_ES", "es_GT", "es_HN",
		"es_MX", "es_NI", "es_PA", "es_PE", "es_PR", "es_PY", "es_SV", "es_US",
		"es_UY", "es_VE", "et", "et_EE", "eu", "eu_ES", "eu_FR", "fa",
		"fa_IR", "fi", "fi_FI", "fo", "fo_FO", "fur", "fur_IT", "fy",
		"fy_DE", "fy_NL", "gl", "gl_ES", "gu", "gu_IN", "ha", "ha_NG",
		"he", "he_IL", "hu", "hu_HU", "is", "is_IS", "it", "it_CH",
		"it_IT", "ku", "ku_TR", "lb", "lb_LU", "ml", "ml_IN", "mn",
		"mn_MN", "mr", "mr_IN", "nah", "nb", "nb_NO", "ne", "ne_NP",
		"nl", "nl_AW", "nl_BE", "nl_NL", "nn", "nn_NO", "no", "om",
		"om_ET", "om_KE", "or", "or_IN", "pa", "pa_IN", "pa_PK", "pap",
		"pap_AN", "pap_AW", "pap_CW", "ps", "ps_AF", "pt", "pt_BR", "pt_PT",
		"so", "so_DJ", "so_ET", "so_KE", "so_SO", "sq", "sq_AL", "sq_MK",
		"sv", "sv_FI", "sv_SE", "sw", "sw_KE", "sw_TZ", "ta", "ta_IN",
		"ta_LK", "te", "te_IN", "tk", "tk_TM", "ur", "ur_IN", "ur_PK",
		"zu", "zu_ZA":
		if v == 1 {
			return 0
		}
		return 1
	case "am", "am_ET", "bh", "fil", "fil_PH", "fr", "fr_BE", "fr_CA",
		"fr_CH", "fr_FR", "fr_LU", "gun", "hi", "hi_IN", "hy", "hy_AM",
		"ln", "ln_CD", "mg", "mg_MG", "nso", "nso_ZA", "ti", "ti_ER",
		"ti_ET", "wa", "wa_BE", "xbr":
		if v == 0 || v == 1 {
			return 0
		}
		return 1
	case "be", "be_BY", "bs", "bs_BA", "hr", "hr_HR", "ru", "ru_RU",
		"ru_UA", "sr", "sr_ME", "sr_RS", "uk", "uk_UA":
		if d == 1 && h != 11 {
			return 0
		}
		if d >= 2 && d <= 4 && (h < 10 || h >= 20) {
			return 1
		}
		return 2
	case "cs", "cs_CZ", "sk", "sk_SK":
		if v == 1 {
			return 0
		}
		if v >= 2 && v <= 4 {
			return 1
		}
		return 2
	case "ga", "ga_IE":
		if v == 1 {
			return 0
		}
		if v == 2 {
			return 1
		}
		return 2
	case "lt", "lt_LT":
		if d == 1 && h != 11 {
			return 0
		}
		if d >= 2 && (h < 10 || h >= 20) {
			return 1
		}
		return 2
	case "sl", "sl_SI":
		switch h {
		case 1:
			return 0
		case 2:
			return 1
		case 3, 4:
			return 2
		}
		return 3
	case "mk", "mk_MK":
		if d == 1 {
			return 0
		}
		return 1
	case "mt", "mt_MT":
		if v == 1 {
			return 0
		}
		if v == 0 || h >= 2 && h <= 10 {
			return 1
		}
		if h >= 11 && h <= 19 {
			return 2
		}
		return 3
	case "lv", "lv_LV":
		if v == 0 {
			return 0
		}
		if d == 1 && h != 11 {
			return 1
		}
		return 2
	case "pl", "pl_PL":
		if v == 1 {
			return 0
		}
		if d >= 2 && d <= 4 && (h < 12 || h > 14) {
			return 1
		}
		return 2
	case "cy", "cy_GB":
		if v == 1 {
			return 0
		}
		if v == 2 {
			return 1
		}
		if v == 8 || v == 11 {
			return 2
		}
		return 3
	case "ro", "ro_RO":
		if v == 1 {
			return 0
		}
		if v == 0 || h >= 1 && h <= 19 {
			return 1
		}
		return 2
	case "ar", "ar_AE", "ar_BH", "ar_DZ", "ar_EG", "ar_IN", "ar_IQ", "ar_JO",
		"ar_KW", "ar_LB", "ar_LY", "ar_MA", "ar_OM", "ar_QA", "ar_SA", "ar_SD",
		"ar_SS", "ar_SY", "ar_TN", "ar_YE":
		if v == 0 {
			return 0
		}
		if v == 1 {
			return 1
		}
		if v == 2 {
			return 2
		}
		if h >= 3 && h <= 10 {
			return 3
		}
		if h >= 11 && h <= 99 {
			return 4
		}
		return 5
	default:
		return 0
	}
}
