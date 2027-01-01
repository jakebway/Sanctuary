package reel

// Files name languages with three letters, Apple's player with two.
var languages = map[string][2]string{
	"eng": {"en", "English"}, "spa": {"es", "Spanish"}, "fre": {"fr", "French"}, "fra": {"fr", "French"}, "ger": {"de", "German"},
	"deu": {"de", "German"}, "ita": {"it", "Italian"}, "por": {"pt", "Portuguese"}, "dut": {"nl", "Dutch"}, "nld": {"nl", "Dutch"},
	"rus": {"ru", "Russian"}, "jpn": {"ja", "Japanese"}, "kor": {"ko", "Korean"}, "chi": {"zh", "Chinese"}, "zho": {"zh", "Chinese"},
	"ara": {"ar", "Arabic"}, "hin": {"hi", "Hindi"}, "tur": {"tr", "Turkish"}, "pol": {"pl", "Polish"}, "swe": {"sv", "Swedish"},
	"nor": {"no", "Norwegian"}, "dan": {"da", "Danish"}, "fin": {"fi", "Finnish"}, "cze": {"cs", "Czech"}, "ces": {"cs", "Czech"},
	"gre": {"el", "Greek"}, "ell": {"el", "Greek"}, "heb": {"he", "Hebrew"}, "hun": {"hu", "Hungarian"}, "tha": {"th", "Thai"},
	"vie": {"vi", "Vietnamese"}, "ukr": {"uk", "Ukrainian"}, "rum": {"ro", "Romanian"}, "ron": {"ro", "Romanian"}, "ind": {"id", "Indonesian"},
	"tam": {"ta", "Tamil"}, "tel": {"te", "Telugu"}, "cat": {"ca", "Catalan"}, "hrv": {"hr", "Croatian"}, "bul": {"bg", "Bulgarian"},
}

func languageCode(s string) string { return languages[s][0] }
func languageName(s string) string { return languages[s][1] }
