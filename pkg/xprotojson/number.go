package xprotojson

import "strconv"

// canonicalInteger returns the base-10 form of a JSON number that is a whole integer.
// protojson accepts values such as 1.0, 1e2 and 100E-2 for integer fields.
func canonicalInteger(s string) (string, bool) {
	neg, rest, ok := splitSign(s)
	if !ok {
		return "", false
	}
	intp, frac, exp, ok := splitNumber(rest)
	if !ok {
		return "", false
	}
	digits, ok := shiftInteger(intp, frac, exp)
	if !ok {
		return "", false
	}
	if digits == "" {
		digits = "0"
	}
	if neg && digits != "0" {
		return "-" + digits, true
	}
	return digits, true
}

func splitSign(s string) (neg bool, rest string, ok bool) {
	if s == "" {
		return false, "", false
	}
	if s[0] == '-' {
		return true, s[1:], s[1:] != ""
	}
	return false, s, true
}

// splitNumber splits a JSON number without its sign into integer, fraction and exponent text.
func splitNumber(s string) (intp, frac string, exp int, ok bool) {
	if s == "" {
		return "", "", 0, false
	}
	var i int
	intp, i, ok = takeInteger(s)
	if !ok {
		return "", "", 0, false
	}
	if i < len(s) && s[i] == '.' {
		frac, i, ok = takeFraction(s, i)
		if !ok {
			return "", "", 0, false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		exp, i, ok = takeExponent(s, i)
		if !ok {
			return "", "", 0, false
		}
	}
	if i != len(s) {
		return "", "", 0, false
	}
	return intp, frac, exp, true
}

func takeInteger(s string) (string, int, bool) {
	if s[0] == '0' {
		return "", 1, true
	}
	if s[0] < '1' || s[0] > '9' {
		return "", 0, false
	}
	j := 1
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	return s[:j], j, true
}

func takeFraction(s string, i int) (string, int, bool) {
	j := i + 1
	if j >= len(s) || s[j] < '0' || s[j] > '9' {
		return "", i, false
	}
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	return trimRightZero(s[i+1 : j]), j, true
}

func takeExponent(s string, i int) (int, int, bool) {
	n, used, ok := parseExp(s[i+1:])
	if !ok {
		return 0, i, false
	}
	return n, i + 1 + used, true
}

func parseExp(s string) (exp, used int, ok bool) {
	if s == "" {
		return 0, 0, false
	}
	i := 0
	if s[0] == '+' || s[0] == '-' {
		i++
	}
	if i >= len(s) || s[i] < '0' || s[i] > '9' {
		return 0, 0, false
	}
	j := i
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	n, err := strconv.ParseInt(s[:j], 10, 32)
	if err != nil {
		return 0, 0, false
	}
	return int(n), j, true
}

func trimRightZero(s string) string {
	for len(s) > 0 && s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	return s
}

// shiftInteger applies the exponent and reports whether every remaining digit is left of the decimal point.
func shiftInteger(intp, frac string, exp int) (string, bool) {
	const maxDigits = 20
	if exp >= 0 {
		if len(frac) > exp || len(intp)+exp > maxDigits {
			return "", false
		}
		num := intp + frac
		for i := 0; i < exp-len(frac); i++ {
			num += "0"
		}
		return num, true
	}
	if frac != "" {
		return "", false
	}
	index := len(intp) + exp
	if index < 0 {
		return "", false
	}
	for i := index; i < len(intp); i++ {
		if intp[i] != '0' {
			return "", false
		}
	}
	return intp[:index], true
}
