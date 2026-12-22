package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func keyConfig(f *fakeAPI, key, extra string) string {
	return f.providerConfig() + fmt.Sprintf("resource \"euronodes_ssh_key\" \"t\" {\n  project_id = \"p-1\"\n  public_key = %q\n%s}\n", key, extra)
}

func TestSSHKey(t *testing.T) {
	f := newFake(t)
	f.sshKeys(false)
	const addr = "euronodes_ssh_key.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             f.destroyed("MySSHKeys"),
		Steps: []resource.TestStep{
			{Config: keyConfig(f, "ssh-ed25519 AAAA laptop\n", ""), Check: resource.TestCheckResourceAttr(addr, "name", "laptop")},
			{Config: keyConfig(f, "ssh-ed25519 AAAA laptop\n", ""), PlanOnly: true},
			{Config: keyConfig(f, "ssh-ed25519 AAAA other-comment", ""), PlanOnly: true},
			{Config: keyConfig(f, "ssh-ed25519 AAAA laptop\n", "  name = \"office\"\n"), ConfigPlanChecks: updates(addr),
				Check: resource.TestCheckResourceAttr(addr, "name", "office")},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"project_id", "public_key"}},
		},
	})
}

func TestSSHKeyExists(t *testing.T) {
	f := newFake(t)
	f.sshKeys(false)
	f.tables["MySSHKeys"] = []row{{"id": "k-1", "name": "x", "ssh_key": "ssh-ed25519 AAAA x"}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: keyConfig(f, "ssh-ed25519 AAAA y", ""), ExpectError: regexp.MustCompile(`(?s)already exists.*import`)}},
	})
	if f.count("UploadSSHKeys") != 0 {
		t.Fatal("uploaded despite the existing key")
	}
}

func TestSSHKeyRefused(t *testing.T) {
	f := newFake(t)
	f.sshKeys(true)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: keyConfig(f, "ssh-ed25519 AAAA y", ""), ExpectError: regexp.MustCompile(`did not accept`)}},
	})
}

func TestKeyBody(t *testing.T) {
	for in, want := range map[string]string{
		"ssh-ed25519 AAAA c\n":               "ssh-ed25519 AAAA",
		"ssh-rsa BBBB":                       "ssh-rsa BBBB",
		"ecdsa-sha2-nistp256 CCCC a b":       "ecdsa-sha2-nistp256 CCCC",
		"ssh-dss DDDD":                       "ssh-dss DDDD",
		"-----BEGIN OPENSSH PRIVATE KEY----": "",
		"ssh-rsa A\nssh-rsa B":               "",
		"ssh-rsa":                            "",
		"":                                   "",
	} {
		got, err := keyBody(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("keyBody(%q) = %q, %v", in, got, err)
		}
	}
}
