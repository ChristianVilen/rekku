package redact

import (
	"net/url"
	"testing"
)

func TestSensitive(t *testing.T) {
	const (
		pem = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\nAAAA\n-----END OPENSSH PRIVATE KEY-----"
		jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"
	)
	tests := []struct {
		name string
		in   string
		want string
		// malformed means that url.Parse refuses in, so scrubURL takes it
		// apart itself.
		malformed bool
	}{
		{name: "empty string"},
		{name: "url userinfo and query", in: "Fetch https://user:pass@host.example/api/v1?token=secret&a=1#frag", want: "Fetch https://host.example/api/v1"},
		{name: "url trailing punctuation", in: "See https://host.example/path?key=123. Also https://u:p@host.example/q?x=1, https://host.example/r?y=2!", want: "See https://host.example/path. Also https://host.example/q, https://host.example/r!"},
		{name: "url token as the user name", in: "git clone https://0123456789abcdef@host.example/x", want: "git clone https://host.example/x"},
		{name: "url password with at", in: "https://user:p@ss@host.example/path%ZZ?token=secret#frag", want: "https://host.example/path%ZZ", malformed: true},
		{name: "url password with at and no path", in: "https://user:p@ss@host.example:badport?token=secret#frag", want: "https://host.example:badport", malformed: true},
		{name: "url user name with at", in: "https://to@ken@host.example/path%ZZ", want: "https://host.example/path%ZZ", malformed: true},
		{name: "url at in path only", in: "https://host.example/@alice/path%ZZ?token=secret#frag", want: "https://host.example/@alice/path%ZZ", malformed: true},
		{name: "url at in authority and path with punctuation", in: "https://user:p@ss@host.example/@alice/path%ZZ?token=secret.", want: "https://host.example/@alice/path%ZZ.", malformed: true},
		{name: "ssh url with a colon before the path", in: "ssh://git@github.com:org/repo", want: "ssh://git@github.com:org/repo", malformed: true},
		{name: "database url", in: "psql postgres://admin:hunter2@db/x", want: "psql postgres://db/x"},
		{name: "url without a user name", in: "redis-cli -u redis://:hunter2@cache:6379/0", want: "redis-cli -u redis://cache:6379/0"},
		{name: "url with two hosts", in: "mongodb+srv://u:p@h1:1,h2:2/db?authSource=admin", want: "mongodb+srv://h1:1,h2:2/db"},
		{name: "url password with brackets", in: "psql 'postgres://admin:hun(ter)[2]@db/x'", want: "psql 'postgres://db/x'"},
		{name: "ssh url with a password", in: "sftp://me:hunter2@host.example/x", want: "sftp://host.example/x"},
		{name: "bearer token", in: "Failed with Bearer abcdef123456", want: "Failed with Bearer [redacted]"},
		{name: "authorization header", in: `curl -H "Authorization: Bearer sk-1234567890" https://api.example.com/v1`, want: `curl -H "Authorization: [redacted]" https://api.example.com/v1`},
		{name: "authorization in json", in: `{"Authorization": "Basic aHVudGVyMg=="}`, want: `{"Authorization": [redacted]}`},
		{name: "api key header", in: `curl -H "X-Api-Key: hunter2" https://api.example.com/v1`, want: `curl -H "X-Api-Key: [redacted]" https://api.example.com/v1`},
		{name: "openai key", in: "bad key sk-ant-1234567890abcd", want: "bad key [redacted]"},
		{name: "github token", in: "push using ghp_1234567890abcdef", want: "push using [redacted]"},
		{name: "github fine-grained token", in: "push using github_pat_11ABCDEFG0123456789_abcdef", want: "push using [redacted]"},
		{name: "slack token", in: "token xoxb-12345-67890-abcdef", want: "token [redacted]"},
		{name: "aws access key ids", in: "use AKIAIOSFODNN7EXAMPLE or ASIAIOSFODNN7EXAMPLE", want: "use [redacted] or [redacted]"},
		{name: "npm token", in: "found npm_abcdefghijklmnopqrstuvwxyz0123456789", want: "found [redacted]"},
		{name: "gitlab token", in: "found glpat-abcdefghij0123456789", want: "found [redacted]"},
		{name: "google key", in: "found AIzaSyA1234567890abcdefghijklmnopqrstuv", want: "found [redacted]"},
		{name: "jwt", in: "sent " + jwt + " to the server", want: "sent [redacted] to the server"},
		{name: "private key", in: "echo '" + pem + "' > key", want: "echo '[redacted]' > key"},
		{name: "private key without its end", in: "echo '-----BEGIN PRIVATE KEY-----\nMIIEvQ", want: "echo '[redacted]"},
		{name: "env assignments", in: `API_KEY=secret123 TOKEN="my tok" DB_PASSWORD=pw CLIENT_SECRET=xyz DB_PASS=pw`, want: "API_KEY=[redacted] TOKEN=[redacted] DB_PASSWORD=[redacted] CLIENT_SECRET=[redacted] DB_PASS=[redacted]"},
		{name: "json", in: `{"password":"hunter2","user":"admin"}`, want: `{"password":[redacted],"user":"admin"}`},
		{name: "json with spaces", in: `{ "password" : "hunter 2" }`, want: `{ "password" : [redacted] }`},
		{name: "json with a quotation mark in the value", in: `{"apiKey":"hun\"ter2"}`, want: `{"apiKey":[redacted]}`},
		{name: "json in a shell string", in: `curl -d "{\"accessToken\":\"hunter 2\"}" x`, want: `curl -d "{\"accessToken\":[redacted]}" x`},
		{name: "json that is cut", in: `{"password":"hunt`, want: `{"password":[redacted]`},
		{name: "yaml", in: "password: hunter2\nuser: admin", want: "password: [redacted]\nuser: admin"},
		{name: "token flag", in: "deploy --token hunter2abc --force", want: "deploy --token [redacted] --force"},
		{name: "token flag with an equals sign", in: "deploy --token=hunter2abc --force", want: "deploy --token=[redacted] --force"},
		{name: "other flags", in: `x --password 'hunter 2' --api-key hunter2 --secret hunter2 --client-secret hunter2`, want: "x --password [redacted] --api-key [redacted] --secret [redacted] --client-secret [redacted]"},
		{name: "curl user", in: "curl -u admin:hunter2 https://host.example/x", want: "curl -u [redacted] https://host.example/x"},
		{name: "curl user after other arguments", in: "curl -d \"a=1&b=2\" \\\n -sSu 'admin:hunter2' https://host.example/x", want: "curl -d \"a=1&b=2\" \\\n -sSu [redacted] https://host.example/x"},
		{name: "curl long user flag", in: "curl -s --user admin:hunter2 x; curl --user=admin:hunter2 x", want: "curl -s --user [redacted] x; curl --user=[redacted] x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := url.Parse(tc.in); tc.malformed && err == nil {
				t.Fatalf("url.Parse(%q) takes the URL", tc.in)
			}
			got := Sensitive(tc.in)
			if got != tc.want {
				t.Errorf("Sensitive(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
			// Some text goes through Sensitive again before a push.
			if again := Sensitive(got); again != got {
				t.Errorf("a second time: %q became %q", got, again)
			}
		})
	}
}

func TestSensitiveKeepsOrdinaryText(t *testing.T) {
	for _, text := range []string{
		"Fetch https://example.com/docs and check cfg[key]: value",
		"git clone ssh://git@github.com/x",
		"The primary_key: id and the cache key: linux",
		`{"key":"name"}`,
		"train --tokenizer x --max-tokens 100 max_tokens=100",
		"login --password-stdin --with-token < file",
		"deploy --token --force",
		"git -u origin",
		"git push -u origin main",
		"curl -O https://example.com/x && git push -u origin main",
		"docker run -u 1000:1000 --user 1000:1000 alpine",
		`curl --user-agent "rekku" https://example.com`,
		"checkout fe1aad7c0b1f4a7d9e2c3b4a5d6e7f8091a2b3c4",
		"if token == nil { return Token::new() }",
		"npm_config_registry is not set",
		`grep "password=" config.txt`,
		"grep -r 'BEGIN PRIVATE KEY' .",
		"file:///tmp/x and docker://alpine:latest",
	} {
		if got := Sensitive(text); got != text {
			t.Errorf("Sensitive(%q) = %q", text, got)
		}
	}
}
