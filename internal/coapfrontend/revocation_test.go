package coapfrontend

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"anchor/internal/coapapi"
	"anchor/internal/db"
	"anchor/internal/domain"
	"anchor/internal/web"

	"github.com/fxamacker/cbor/v2"
	piondtls "github.com/pion/dtls/v3"
	coapdtls "github.com/plgd-dev/go-coap/v3/dtls"
	"github.com/plgd-dev/go-coap/v3/message"
	"github.com/plgd-dev/go-coap/v3/message/codes"
	"github.com/plgd-dev/go-coap/v3/message/pool"
	coapnet "github.com/plgd-dev/go-coap/v3/net"
	"github.com/plgd-dev/go-coap/v3/net/responsewriter"
	"github.com/plgd-dev/go-coap/v3/options"
	"github.com/plgd-dev/go-coap/v3/udp/client"
)

// revocationFixture connects a real DTLS device to a real frontend, which talks
// to a real Anchor. Anchor is not told where the frontend is, as if it could not
// reach it when the credential changes.
type revocationFixture struct {
	store          *db.Store
	organisationID int64
	runtime        *Runtime
	device         *client.Conn
	deviceRequests atomic.Int64
}

func newRevocationFixture(t *testing.T) *revocationFixture {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open(ctx, db.Config{Dialect: db.DialectSQLite, DSN: filepath.Join(t.TempDir(), "anchor.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	fixture := &revocationFixture{store: store}
	if fixture.organisationID, err = store.CreateOrganisation(ctx, domain.Organisation{Name: "Test"}); err != nil {
		t.Fatalf("create organisation: %v", err)
	}
	modelID, err := store.CreateDeviceModel(ctx, domain.DeviceModel{OrganisationID: fixture.organisationID, Name: "CoAP", ExpectedHeartbeatSeconds: 60, ExpectedProtocol: "coap"})
	if err != nil {
		t.Fatalf("create model: %v", err)
	}
	psk := []byte("0123456789abcdef")
	if _, err := store.SaveDeviceWithCoAPCredential(ctx, domain.DeviceWithCoAPCredential{
		Device:     domain.Device{ID: "device-1", OrganisationID: fixture.organisationID, DeviceModelID: modelID, SoftwareVersions: domain.SoftwareVersions{}},
		Credential: domain.CoAPCredential{DeviceID: "device-1", PSKIdentity: "device-1", PSK: psk, Enabled: true},
	}); err != nil {
		t.Fatalf("save device: %v", err)
	}
	anchor := httptest.NewServer(web.NewServer(store, web.ServerConfig{CoAPInternalToken: "token", CoAPIntegrationEnabled: true}))
	t.Cleanup(anchor.Close)

	config := Config{UDPListenAddr: "127.0.0.1:0", ControlListenAddr: "127.0.0.1:0", AnchorURL: anchor.URL, BearerToken: "token", HTTPTimeout: 3 * time.Second, CoAPExchangeTimeout: time.Second, IdleSweepInterval: time.Minute, MaxAssociations: 4, MaxConcurrentHandshakes: 4, MaxBodyBytes: 64 << 10}
	anchorClient, err := NewHTTPAnchorClient(anchor.URL, "token", nil)
	if err != nil {
		t.Fatalf("create Anchor client: %v", err)
	}
	if fixture.runtime, err = NewRuntime(config, anchorClient, nil); err != nil {
		t.Fatalf("create runtime: %v", err)
	}
	listener, err := coapnet.NewDTLSListener("udp4", config.UDPListenAddr, fixture.runtime.dtlsConfig())
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := fixture.runtime.newCoAPServer()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close(); <-done })

	fixture.device, err = coapdtls.Dial(listener.Addr().String(), &piondtls.Config{PSK: func([]byte) ([]byte, error) { return psk, nil }, PSKIdentityHint: []byte("device-1"), CipherSuites: []piondtls.CipherSuiteID{piondtls.TLS_PSK_WITH_AES_128_CCM_8}, ExtendedMasterSecret: piondtls.RequireExtendedMasterSecret},
		options.WithHandlerFunc(func(w *responsewriter.ResponseWriter[*client.Conn], _ *pool.Message) {
			fixture.deviceRequests.Add(1)
			body, _ := cbor.Marshal(21)
			_ = w.SetResponse(codes.Content, message.AppCBOR, bytes.NewReader(body))
		}))
	if err != nil {
		t.Fatalf("connect device: %v", err)
	}
	t.Cleanup(func() { _ = fixture.device.Close() })
	if !fixture.sendTelemetry() {
		t.Fatal("telemetry refused before the revocation")
	}
	if !fixture.runtime.Registry().Status("device-1").Connected {
		t.Fatal("the device has no association")
	}
	return fixture
}

func (f *revocationFixture) sendTelemetry() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	body, _ := cbor.Marshal(map[string]any{"temperature": 20})
	response, err := f.device.Post(ctx, "/dp", message.AppCBOR, bytes.NewReader(body))
	return err == nil && response.Code() == codes.Changed
}

func (f *revocationFixture) waitForDisconnection(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if !f.runtime.Registry().Status("device-1").Connected {
			return
		}
	}
	t.Fatal("the revoked device keeps its association")
}

func TestRevokedDeviceLosesItsAssociation(t *testing.T) {
	t.Parallel()

	for name, revoke := range map[string]func(*revocationFixture) error{
		"disabled": func(f *revocationFixture) error {
			return f.store.EnableCoAPCredential(context.Background(), "device-1", f.organisationID, false)
		},
		"replaced": func(f *revocationFixture) error {
			_, err := f.store.ReplaceCoAPCredential(context.Background(), domain.CoAPCredential{DeviceID: "device-1", PSKIdentity: "device-1", PSK: []byte("another-secret-0"), Enabled: true}, f.organisationID)
			return err
		},
		"disabled then enabled": func(f *revocationFixture) error {
			if err := f.store.EnableCoAPCredential(context.Background(), "device-1", f.organisationID, false); err != nil {
				return err
			}
			return f.store.EnableCoAPCredential(context.Background(), "device-1", f.organisationID, true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := newRevocationFixture(t)
			if err := revoke(fixture); err != nil {
				t.Fatalf("revoke credential: %v", err)
			}
			if fixture.sendTelemetry() {
				t.Fatal("telemetry from a revoked device was accepted")
			}
			fixture.waitForDisconnection(t)
		})
	}
}

func TestRevokedDeviceReceivesNoTask(t *testing.T) {
	t.Parallel()

	fixture := newRevocationFixture(t)
	dispatch := func(id int64) {
		t.Helper()
		body, _ := json.Marshal(coapapi.TaskProjection{ID: id, DeviceID: "device-1", Type: domain.TaskTypeRead, ReadPaths: []string{"/secret"}})
		var res *httptest.ResponseRecorder
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			req := httptest.NewRequest(http.MethodPost, "/internal/coap/v1/tasks/42/dispatch", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer token")
			res = httptest.NewRecorder()
			fixture.runtime.ControlHandler().ServeHTTP(res, req)
			// The device can still be busy with the check that follows telemetry.
			if res.Code == http.StatusAccepted {
				return
			}
		}
		t.Fatalf("dispatch refused: %d %s", res.Code, res.Body.String())
	}

	dispatch(42)
	// Wait for its report too: sent after the revocation, it would already close
	// the association.
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		metrics := fixture.runtime.metricSnapshot()
		if metrics.DispatchCompleted+metrics.DispatchFailed == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first task did not finish")
		}
	}
	if fixture.deviceRequests.Load() == 0 {
		t.Fatal("a trusted device received nothing")
	}
	if err := fixture.store.EnableCoAPCredential(context.Background(), "device-1", fixture.organisationID, false); err != nil {
		t.Fatalf("disable credential: %v", err)
	}
	before := fixture.deviceRequests.Load()
	dispatch(42)
	fixture.waitForDisconnection(t)
	if got := fixture.deviceRequests.Load(); got != before {
		t.Fatalf("a revoked device received %d request(s)", got-before)
	}
}
