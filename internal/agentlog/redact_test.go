package agentlog

import (
	"strings"
	"testing"
	"time"
)

func TestRedactOperatorSecretShapes(t *testing.T) {
	for _, c := range []struct{ in, secret string }{
		{`export AWS_SECRET_ACCESS_KEY="wJalrXUtnFEMIK7MDENGbPxRfiCYEXAMPLEKEY"`, "wJalr"},
		{`aws_secret_access_key = wJalrXUtnFEMIK7MDENGbPxRfiCYEXAMPLEKEY`, "wJalr"},
		{`aws_session_token = FwoGZXIvYXdzEJr//////////wEaDEXAMPLETOKEN`, "FwoGZ"},
		{`machine api.example.com login bob password Hunter2Secret`, "Hunter2"},
		{"machine api.example.com\n  login bob\n  password Hunter2Secret", "Hunter2"},
		{`{"type":"service_account","private_key_id":"abc123def456","client_secret":"GOCSPX-abcdefghijkl"}`, "abc123"},
		{`{"type":"service_account","private_key_id":"abc123def456","client_secret":"GOCSPX-abcdefghijkl"}`, "GOCSPX"},
		{`{"password": "Hunter2Secret"}`, "Hunter2"},
		{`DefaultEndpointsProtocol=https;AccountName=acct;AccountKey=abcdEFGHijklMNOP1234567890==;EndpointSuffix=core.windows.net`, "abcdEFGH"},
		{`sshpass -p 'Hunter2Secret' ssh root@10.0.0.5`, "Hunter2"},
		{`sshpass -pHunter2Secret ssh root@10.0.0.5`, "Hunter2"},
		{`curl -u admin:Hunter2Secret https://10.0.0.5/api`, "Hunter2"},
		{`curl -s --user 'admin:Hunter2Secret' https://10.0.0.5/api`, "Hunter2"},
		{`mysql -u root -pHunter2Secret -h 10.0.0.5`, "Hunter2"},
		{`postgres://ss:Hunter2/Secret@10.0.0.5/db`, "Hunter2"},
		{`MYSQL_PWD=Hunter2Secret mysql`, "Hunter2"},
		{"PuTTY-User-Key-File-3: ssh-ed25519\nPrivate-Lines: 1\nAAAAIEHunter2SecretKeyMaterialAAAAAAAAAAAAAAAA", "Hunter2"},
		{`smbclient //10.0.0.5/c$ -U 'corp\admin%Hunter2Secret'`, "Hunter2"},
		{`export PASSWORD=Hunter2Secret`, "Hunter2"},
		{`password = Hunter2Secret`, "Hunter2"},
		{`token=Hunter2Secret`, "Hunter2"},
		{`DB_PASSWORD : Hunter2Secret`, "Hunter2"},
		{"smtp:\n  password: Hunter2Secret", "Hunter2"},
	} {
		if r := Redact(c.in); strings.Contains(r, c.secret) || !strings.Contains(r, "redacted") {
			t.Errorf("Redact(%q) = %q", c.in, r)
		}
	}
}

func TestRedactLeavesTargetLootAndLookalikes(t *testing.T) {
	for _, keep := range []string{
		`psexec.py corp.local/admin:Hunter2Secret@10.0.0.5`,
		`nxc smb 10.0.0.0/24 -u admin -p Hunter2Secret`,
		`xfreerdp /u:admin /p:Hunter2Secret /v:10.0.0.5`,
		`az login --service-principal -u appid -p Hunter2Secret --tenant t`,
		`Administrator:500:aad3b435b51404eeaad3b435b51404ee:31d6cfe0d16ae931b73c59d7e0c089c0:::`,
		`doIFujCCBbagAwIBBaEDAgEWooIEtTCCBLFhggStMIIEqaADAgEFoQ0bC0NPUlAuTE9DQUyiIDAeoAMCAQKhFzAVGwZrcmJ0Z3QbC0NPUlAuTE9DQUw=`,
		`Author: Jane Doe <jane@example.com>`,
		`if token == x then`,
		`mysql -u root -p mydb`,
		`mysql -h 10.0.0.5 -P 3306 -u root`,
		`nmap -p 445,3389 10.0.0.5`,
		`http://h:8080/a@b`,
		`https://example.com:443/users/@alice`,
		`PWD=/home/kali`,
		`OLDPWD=/tmp`,
		`passwd:         files systemd`,
		`grep -rn "password" .`,
		`echo "Enter password:"`,
		`{"token_count": 12}`,
		`nmap --script mysql-info -p3306 10.0.0.5`,
		`the default password is admin`,
		`author = Jane`,
		`http://h:8080?x=a@b`,
		`curl-config -u x:y`,
	} {
		if r := Redact(keep); r != keep {
			t.Errorf("Redact(%q) = %q, want unchanged", keep, r)
		}
	}
}

func TestRedactStaysLinear(t *testing.T) {
	if raceDetector {
		t.Skip("timings are meaningless under the race detector")
	}
	for _, in := range []string{
		strings.Repeat("x_token", 1<<17),
		strings.Repeat("http://a:", 1<<17),
		strings.Repeat(" --password", 1<<17),
		strings.Repeat("password = ", 1<<17),
		strings.Repeat(`{"password":`, 1<<17),
		strings.Repeat("machine a ", 1<<17),
		strings.Repeat("curl -u a ", 1<<17),
		strings.Repeat("mysql -p", 1<<17),
	} {
		st := time.Now()
		_ = Redact(in)
		if d := time.Since(st); d > 5*time.Second {
			t.Errorf("Redact of %d bytes took %v", len(in), d)
		}
	}
}
