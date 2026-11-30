package tools

import (
	"strings"
	"unicode/utf8"
)

var brands = []string{"paypal", "chase", "bankofamerica", "wellsfargo", "microsoft", "apple", "amazon", "netflix", "medicare", "irs", "ssa", "fedex", "usps", "ezpass", "firstnational"}

// ownLabels are a brand's real domain labels that do not spell the brand
// exactly, so they are not reported as imitations of it.
var ownLabels = map[string]string{"e-zpassny": "ezpass", "e-zpass": "ezpass"}

// lookalike names the brand a domain imitates, or "". It reads the label
// before the public suffix and flags it when, after undoing look-alike
// characters, it:
//   - spells a brand with swapped characters (paypa1, pаypal in Cyrillic),
//   - has a brand as a whole hyphen-separated word (chase-verify),
//   - starts or ends with a brand of 6+ letters (paypalsecure, myamazon),
//   - is one or two typos from a brand of 6+ letters (amazom, wellsfarg0).
//
// Shorter brands (irs, usps, chase) only match as whole words, so
// "firstnational" no longer flags irs.
func lookalike(host string) string {
	label := mainLabel(host)
	if label == "" {
		return ""
	}
	if _, own := ownLabels[label]; own || containsWord(brands, label) {
		return "" // the brand's own name, spelled with plain letters
	}
	skel := skeleton(label)
	words := strings.Split(skel, "-")
	flat := strings.ReplaceAll(skel, "-", "")
	for _, b := range brands {
		switch {
		case flat == b:
			return b // only reachable through swapped characters or hyphens
		case containsWord(words, b):
			return b
		case len(b) >= 6 && (strings.HasPrefix(flat, b) || strings.HasSuffix(flat, b)):
			return b
		case len(b) >= 6 && nearBrand(flat, words, b):
			return b
		}
	}
	return ""
}

// nearBrand checks the whole label and each hyphen word (welsfargo-alerts,
// firstnationai-bank) for a brand with typos. Fuzzy prefixes are left out on
// purpose: they flagged ordinary words such as "amazing" as amazon.
func nearBrand(flat string, words []string, b string) bool {
	for _, c := range append([]string{flat}, words...) {
		if editDistance(c, b) <= maxTypos(b) {
			return true
		}
	}
	return false
}

func maxTypos(brand string) int {
	if len(brand) >= 10 {
		return 2
	}
	return 1
}

func containsWord(words []string, w string) bool {
	for _, x := range words {
		if x == w {
			return true
		}
	}
	return false
}

// mainLabel is the registrable name without its suffix ("paypal" for
// "login.paypal.com"), decoded from punycode when needed.
func mainLabel(host string) string {
	reg := registrable(strings.ToLower(strings.TrimSuffix(host, ".")))
	label, _, _ := strings.Cut(reg, ".")
	if strings.HasPrefix(label, "xn--") {
		if dec, ok := punyDecode(label[4:]); ok {
			return dec
		}
	}
	return label
}

// confusables maps characters that render like Latin letters to those
// letters: digits, and common Cyrillic and Greek homoglyphs.
var confusables = map[rune]string{
	'0': "o", '1': "l", '3': "e", '4': "a", '5': "s", '7': "t", '8': "b", '9': "g", '|': "l",
	'а': "a", 'в': "b", 'е': "e", 'ё': "e", 'к': "k", 'м': "m", 'н': "h", 'о': "o", 'р': "p",
	'с': "c", 'т': "t", 'у': "y", 'х': "x", 'і': "i", 'ї': "i", 'ј': "j", 'ѕ': "s", 'ԁ': "d",
	'ɡ': "g", 'ı': "i", 'ӏ': "l", 'ո': "n", 'ս': "u",
	'α': "a", 'β': "b", 'ε': "e", 'ι': "i", 'κ': "k", 'ν': "v", 'ο': "o", 'ρ': "p", 'τ': "t", 'υ': "u", 'χ': "x",
}

// skeleton rewrites a label into the plain letters it looks like, then folds
// two-letter tricks: "rn" reads as "m", "vv" as "w", "cl" as "d".
func skeleton(label string) string {
	var b strings.Builder
	for _, r := range label {
		if s, ok := confusables[r]; ok {
			b.WriteString(s)
		} else {
			b.WriteRune(r)
		}
	}
	return strings.NewReplacer("rn", "m", "vv", "w", "cl", "d").Replace(b.String())
}

// editDistance is the optimal-string-alignment distance: insertions,
// deletions, substitutions and swaps of neighbouring letters each cost one.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

// punyDecode decodes one punycode label (RFC 3492) without its "xn--"
// prefix. It is here so the tools package needs no extra dependency.
func punyDecode(s string) (string, bool) {
	const (
		base, tmin, tmax, skew, damp = 36, 1, 26, 38, 700
		initialBias, initialN        = 72, 128
	)
	var out []rune
	if i := strings.LastIndexByte(s, '-'); i >= 0 {
		for _, r := range s[:i] {
			if r >= utf8.RuneSelf {
				return "", false
			}
			out = append(out, r)
		}
		s = s[i+1:]
	}
	adapt := func(delta, numPoints int, first bool) int {
		if first {
			delta /= damp
		} else {
			delta /= 2
		}
		delta += delta / numPoints
		k := 0
		for delta > ((base-tmin)*tmax)/2 {
			delta /= base - tmin
			k += base
		}
		return k + (base-tmin+1)*delta/(delta+skew)
	}
	n, i, bias := initialN, 0, initialBias
	for pos := 0; pos < len(s); {
		oldi, w := i, 1
		for k := base; ; k += base {
			if pos >= len(s) {
				return "", false
			}
			c := s[pos]
			pos++
			var digit int
			switch {
			case c >= 'a' && c <= 'z':
				digit = int(c - 'a')
			case c >= '0' && c <= '9':
				digit = int(c-'0') + 26
			default:
				return "", false
			}
			i += digit * w
			t := k - bias
			if t < tmin {
				t = tmin
			} else if t > tmax {
				t = tmax
			}
			if digit < t {
				break
			}
			w *= base - t
			if w > 1<<20 || i > 1<<24 {
				return "", false
			}
		}
		bias = adapt(i-oldi, len(out)+1, oldi == 0)
		n += i / (len(out) + 1)
		i %= len(out) + 1
		if n < 0 || n > utf8.MaxRune {
			return "", false
		}
		out = append(out[:i], append([]rune{rune(n)}, out[i:]...)...) // #nosec G115 -- n is range-checked to [0, MaxRune] just above
		i++
	}
	return string(out), true
}
