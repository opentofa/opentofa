// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource

import (
	"strings"
	"testing"
)

func TestLooksSecret(t *testing.T) {
	tests := []struct{ path, content, want string }{
		{"/etc/web/site.key", "", "its name"},
		{"/etc/web/htpasswd", "", "its name"},
		{"/etc/web/.env", "", "its name"},
		{"/etc/web/a", "-----BEGIN RSA PRIVATE KEY-----\n", "private key"},
		{"/etc/web/a", "-----BEGIN CERTIFICATE-----\nAb1\n-----END CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----\n", "private key"},
		{"/etc/web/a", "proxy_pass http://me:hunter2@db/;\n", "address with a password"},
		{"/etc/web/a", "redis://:hunter2@db\n", "address with a password"},
		{"/etc/web/a", "me:$apr1$x$y\n", "password or a token"},
		{"/etc/web/a", "me:$2y$05$abc\n", "password or a token"},
		{"/etc/web/a", "id AKIAABCDEFGHIJKLMNOP\n", "password or a token"},
		{"/etc/web/a", "add_header X \"Bearer abcdefgh\";\n", "password or a token"},
		{"/etc/web/a", "x \"Basic bWU6aHVudGVyMg==\"\n", "password or a token"},
		{"/etc/web/a", "password = hunter2\n", "setting"},
		{"/etc/web/a", "  \"db_password\": \"hunter2\",\n", "setting"},
		{"/etc/web/a", "requirepass hunter2\nmasterauth x\npass hunter2\n", "setting"},
		{"/etc/web/a", "proxy_set_header X-Api-Key abc;\n", "setting"},
		{"/etc/web/a", "password:\n  hunter2\n", "setting"},
		{"/etc/web/a", "<password>hunter2</password>\n", "setting"},
		{"/etc/web/a", "#password=hunter2\n", "setting"},
		{"/etc/web/a", "use_token on; token abc;\n", "setting"},
		{"/etc/web/a", "$config['secret_x'] = 'abc';\n", "setting"},
		{"/etc/web/a", "x 0123456789abcdef0123456789abcdef\n", "random"},
		{"/etc/web/a", "x Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5MEFCQ0Q=\n", "random"},
		{"/etc/web/nginx.conf", "user www-data;\nserver_tokens build; # hidden\nssl_protocols TLSv1.2 TLSv1.3;\nssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256;\nssl_certificate_key /etc/web/site.key;\nproxy_pass http://127.0.0.1:8080/;\n", ""},
		{"/etc/ssh/sshd_config", "PasswordAuthentication no\n#PermitEmptyPasswords no\n# To disable passwords, change this\n# Basic Settings\nPermitRootLogin prohibit-password\n", ""},
		{"/etc/ssh/a.pub", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefgh me\n", ""},
		{"/etc/web/site.crt", "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUabcdefghijkl0123456789ABCDEFGH\n-----END CERTIFICATE-----\n", ""},
	}
	for _, tt := range tests {
		got := LooksSecret(tt.path, []byte(tt.content))
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s %q: got %q, want %q", tt.path, tt.content, got, tt.want)
		}
		if strings.Contains(got, "hunter2") {
			t.Errorf("the reason %q tells the secret", got)
		}
	}
}
