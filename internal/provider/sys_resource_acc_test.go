package provider

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// testAccProtoV6ProviderFactories is shared by every acceptance test in
// this package - it wires up the provider under test as a Terraform
// Plugin Protocol v6 server for terraform-plugin-testing to drive.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"switchos": providerserver.NewProtocol6WithError(New("test")()),
}

// testAccHost/testAccUsername/testAccPassword identify the real device
// these acceptance tests validate against. Overridable via env vars so
// the same tests can be pointed at a different device; default to the
// CSS106P/RB260GS unit used during development (192.168.88.3, admin
// with a blank password).
func testAccHost() string {
	if v := os.Getenv("SWITCHOS_TEST_HOST"); v != "" {
		return v
	}
	return "192.168.88.1"
}

func testAccUsername() string {
	if v := os.Getenv("SWITCHOS_TEST_USERNAME"); v != "" {
		return v
	}
	return "admin"
}

func testAccPassword() string {
	// Intentionally no fallback beyond "": the default test device is
	// configured with a blank admin password.
	return os.Getenv("SWITCHOS_TEST_PASSWORD")
}

// testAccDialOrSkip fails/skips the calling test up front if the real
// device isn't reachable, and returns a connected client plus its
// current Sys snapshot for building a non-mutating test config from.
func testAccDialOrSkip(t *testing.T) (*switchos.Client, *switchos.Sys) {
	t.Helper()

	if os.Getenv("TF_ACC") == "" {
		t.Skip(`Acceptance tests skipped unless env "TF_ACC" is set`)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := switchos.Dial(ctx, "http://"+testAccHost(), testAccUsername(), testAccPassword())
	if err != nil {
		t.Skipf("skipping: could not reach real device at %s: %v", testAccHost(), err)
	}

	sys, err := client.GetSys(ctx)
	if err != nil {
		t.Skipf("skipping: could not read Sys from %s: %v", testAccHost(), err)
	}

	return client, sys
}

// TestAccProvider_RealDevice validates end-to-end connectivity and the
// switchos_sys resource against a real MikroTik SwOS device (see
// testAccHost/testAccUsername/testAccPassword). It's non-mutating: the
// applied config reasserts the device's own current identity, so a
// successful apply leaves the device's configuration unchanged (SwOS's
// Sys page is a full-page replace, so this still writes to the device -
// just with the same values it already had).
//
// Requires TF_ACC=1 to run (standard terraform-plugin-testing gate) and
// skips gracefully (not fails) if the device is unreachable, matching
// how earlier manual validation in this session handled transient
// connectivity issues against the same hardware.
func TestAccProvider_RealDevice(t *testing.T) {
	_, sys := testAccDialOrSkip(t)

	identity := ""
	if sys.Identity != nil {
		identity = *sys.Identity
	}

	config := fmt.Sprintf(`
provider "switchos" {
  host     = %[1]q
  username = %[2]q
  password = %[3]q
}

resource "switchos_sys" "test" {
  identity = %[4]q
}
`, testAccHost(), testAccUsername(), testAccPassword(), identity)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("switchos_sys.test", "identity", identity),
					resource.TestCheckResourceAttrSet("switchos_sys.test", "mac_address"),
					resource.TestCheckResourceAttrSet("switchos_sys.test", "serial_number"),
				),
			},
		},
	})
}
