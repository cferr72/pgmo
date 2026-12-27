package pgmo

import "testing"

// Every secret a subscription's connection string can hold is masked, not
// the password alone.
func TestMaskConnInfo(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"host=h user=u":          "host=h user=u",
		"host=h user=u password": MaskedPassword, // not parsed
		"host=h user=u password=S1 sslpassword=S2": "host=h user=u password=" + MaskedPassword + " sslpassword=" + MaskedPassword,
		"user=u host=h sslpassword='S 2'":          "host=h user=u sslpassword=" + MaskedPassword,
		"postgresql://u@h/d?sslpassword=S2":        "host=h dbname=d user=u sslpassword=" + MaskedPassword,
		"host=h oauth_client_secret=S3":            "host=h oauth_client_secret=" + MaskedPassword,
		"host=h scram_client_key=S4 scram_server_key=S5": "host=h scram_client_key=" + MaskedPassword +
			" scram_server_key=" + MaskedPassword,
		"host=h password='' sslkey=/k": "host=h password='' sslkey=/k",
	} {
		if got := maskConnInfo(in); got != want {
			t.Errorf("maskConnInfo(%q) = %q, want %q", in, got, want)
		}
	}
}
