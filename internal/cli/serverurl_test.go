package cli

import "testing"

func TestServerURL(t *testing.T) {
	for in, want := range map[string]string{
		"ss.example.com":                    "https://ss.example.com:8444",
		"https://ss.example.com":            "https://ss.example.com:8444",
		"https://ss.example.com/":           "https://ss.example.com:8444",
		"ss.example.com:8444":               "https://ss.example.com:8444",
		"https://ss.example.com:8445/login": "https://ss.example.com:8444",
		"https://ss.example.com:8443":       "https://ss.example.com:8444",
		"10.0.0.2":                          "https://10.0.0.2:8444",
		"[fd00::2]":                         "https://[fd00::2]:8444",
		"https://127.0.0.1:29444":           "https://127.0.0.1:29444",
		"  ss.example.com  ":                "https://ss.example.com:8444",
	} {
		got, err := serverURL(in)
		if err != nil || got != want {
			t.Errorf("serverURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "https://", "ftp://x"} {
		if _, err := serverURL(bad); err == nil {
			t.Errorf("serverURL(%q) accepted", bad)
		}
	}
	if got := consoleURLFor("https://ss.example.com:8444"); got != "https://ss.example.com:8445" {
		t.Errorf("console: %s", got)
	}
	if serverName("https://ss.example.com:8444") != "ss.example.com" || serverName("https://h:29444") != "h:29444" {
		t.Error("serverName")
	}
}
