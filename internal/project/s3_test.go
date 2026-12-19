package project

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestS3InventoryOptions(t *testing.T) {
	dir := t.TempDir()
	check := func(extra string) S3Read {
		t.Helper()
		fixture(t, dir, "backend.tf", `terraform {
 backend "s3" {
   bucket = "test"
   key = "example.tfstate"
   use_lockfile = true
   region = "ap-northeast-2"
   profile = "work"
   use_path_style = true
   endpoints = { s3 = "https://storage.example.test" }
   `+extra+`
 }
}`)
		c, err := Inspect(dir)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(c)
		if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "storage.example") {
			t.Fatal("serialized private S3 settings")
		}
		return c.S3
	}
	v := check(`assume_role = { role_arn = "role", session_name="test" }`)
	if v.Unsupported || v.Region != "ap-northeast-2" || v.Profile != "work" || v.Endpoint != "https://storage.example.test" || !v.PathStyle || v.Role != "role" || v.Session != "test" {
		t.Fatalf("%+v", v)
	}
	for _, setting := range []string{`secret_key="SECRET"`, `assume_role={role_arn="role",external_id="SECRET"}`, `shared_credentials_files=["path"]`, `allowed_account_ids=["123"]`, `assume_role_with_web_identity={role_arn="role"}`} {
		if !check(setting).Unsupported {
			t.Fatal("unrecognized auth must not fall back to another identity")
		}
	}
}
