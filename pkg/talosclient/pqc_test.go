package talosclient_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/siderolabs/talos-cloud-controller-manager/pkg/talosclient"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/gendata"
	"github.com/siderolabs/talos/pkg/machinery/role"
)

// TestNewWithPostQuantumCredentials checks that the client can load credentials issued by a
// post-quantum (ML-DSA) Talos API CA, as made by `talosctl rotate-ca --with-pqc`.
func TestNewWithPostQuantumCredentials(t *testing.T) {
	t.Setenv("TALOS_ENDPOINTS", "127.0.0.1")

	contract, err := config.ParseContractFromVersion(gendata.VersionTag)
	if err != nil {
		t.Fatal(err)
	}

	bundle, err := secrets.NewBundle(secrets.NewFixedClock(time.Now()), contract, secrets.WithPQC(secrets.PKITalos))
	if err != nil {
		t.Fatal(err)
	}

	crt, err := bundle.GenerateTalosAPIClientCertificateWithTTL(role.MakeSet(role.Reader), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	cfg := clientconfig.NewConfig("test", []string{"127.0.0.1"}, bundle.Certs.OS.Crt, crt)

	path := filepath.Join(t.TempDir(), "talosconfig")
	if err = cfg.Save(path); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TALOSCONFIG", path)

	if _, err = talosclient.New(context.Background()); err != nil {
		t.Fatalf("create client with ML-DSA credentials: %s", err)
	}
}
