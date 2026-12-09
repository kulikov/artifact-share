package service

import "strings"

const maxSlugBytes = 60

var cyrillicToLatin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e", 'ж': "zh", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
}

func ArtifactPath(id, title string) string {
	return "/" + id + "/" + slug(title)
}

func slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		latin, isCyrillic := cyrillicToLatin[r]
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			latin = string(r)
		case isCyrillic:
		default:
			dash = true
			continue
		}
		if latin == "" {
			continue
		}

		if dash && b.Len() > 0 {
			b.WriteByte('-')
		}
		dash = false
		b.WriteString(latin)
	}

	s := b.String()
	if len(s) > maxSlugBytes {
		cut := s[:maxSlugBytes]
		if s[maxSlugBytes] != '-' {
			if at := strings.LastIndexByte(cut, '-'); at > 0 {
				cut = cut[:at]
			}
		}
		s = strings.TrimRight(cut, "-")
	}

	if s == "" {
		return "untitled"
	}
	return s
}
