package task

func ValidSKU(s string) bool {
	if len(s) != 10 || s[3] != '-' || s[8] != '-' {
		return false
	}
	sum := 0
	for i := 0; i < 3; i++ {
		c := s[i]
		if c < 'A' || c > 'Z' {
			return false
		}
		sum += int(c-'A'+1) * (i + 1)
	}
	for i := 0; i < 4; i++ {
		c := s[4+i]
		if c < '0' || c > '9' {
			return false
		}
		sum += int(c-'0') * (i + 4)
	}
	ch := s[9]
	if ch < 'A' || ch > 'Z' {
		return false
	}
	return int(ch-'A') == sum%26
}
