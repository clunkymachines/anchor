// Command coapdevice is a CoAP over DTLS device driven by the end-to-end tests.
//
// It reads one command per line on standard input and writes one JSON event per
// line on standard output. Commands:
//
//	telemetry {"temperature":21}   POST /dp
//	heartbeat                      POST /hb
//	rebind                         change the UDP source port, like a NAT would
//
// It also serves the read, write and firmware requests that Anchor sends.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"anchor/internal/sim"

	"github.com/fxamacker/cbor/v2"
	piondtls "github.com/pion/dtls/v3"
	coapdtls "github.com/plgd-dev/go-coap/v3/dtls"
	"github.com/plgd-dev/go-coap/v3/message"
	"github.com/plgd-dev/go-coap/v3/message/codes"
	"github.com/plgd-dev/go-coap/v3/message/pool"
	"github.com/plgd-dev/go-coap/v3/net/responsewriter"
	"github.com/plgd-dev/go-coap/v3/options"
	"github.com/plgd-dev/go-coap/v3/udp/client"
)

const (
	cidLength      = 8
	requestTimeout = 5 * time.Second
	responseTime   = 300 * time.Millisecond
	installTime    = 300 * time.Millisecond
)

type event map[string]any

var outputMu sync.Mutex

func emit(e event) {
	line, err := json.Marshal(e)
	if err != nil {
		line = []byte(`{"event":"error","message":"cannot encode event"}`)
	}
	outputMu.Lock()
	defer outputMu.Unlock()
	fmt.Println(string(line))
}

type device struct {
	conn *client.Conn

	mu        sync.Mutex
	resources map[string]any
}

func main() {
	var (
		addr     = flag.String("addr", "127.0.0.1:5684", "CoAPS address of the frontend")
		identity = flag.String("identity", "", "PSK identity")
		pskHex   = flag.String("psk", "", "pre-shared key in hexadecimal")
		cid      = flag.Bool("cid", true, "offer a DTLS Connection ID")
	)
	flag.Parse()
	if err := run(*addr, *identity, *pskHex, *cid); err != nil {
		emit(event{"event": "error", "message": err.Error()})
		os.Exit(1)
	}
}

func run(addr, identity, pskHex string, cid bool) error {
	psk, err := hex.DecodeString(pskHex)
	if err != nil {
		return fmt.Errorf("decode psk: %w", err)
	}
	nat, err := newRelay(addr)
	if err != nil {
		return err
	}
	defer nat.close()

	d := &device{resources: map[string]any{"/battery": 87, "/config/interval": 60}}
	config := &piondtls.Config{
		PSK:                  func([]byte) ([]byte, error) { return psk, nil },
		PSKIdentityHint:      []byte(identity),
		CipherSuites:         []piondtls.CipherSuiteID{piondtls.TLS_PSK_WITH_AES_128_CCM_8},
		ExtendedMasterSecret: piondtls.RequireExtendedMasterSecret,
	}
	if cid {
		config.ConnectionIDGenerator = piondtls.RandomCIDGenerator(cidLength)
	}
	session, err := piondtls.Dial("udp4", nat.address(), config)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	handshake, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	if err := session.HandshakeContext(handshake); err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	d.conn = coapdtls.Client(session,
		options.WithHandlerFunc(d.handle),
		options.WithInactivityMonitor(time.Duration(0), func(*client.Conn) {}),
		options.WithErrors(func(err error) { fmt.Fprintln(os.Stderr, err) }),
	)
	defer d.conn.Close()
	emit(event{"event": "connected"})
	go func() {
		<-d.conn.Done()
		emit(event{"event": "closed"})
	}()

	commands := bufio.NewScanner(os.Stdin)
	for commands.Scan() {
		name, argument, _ := strings.Cut(strings.TrimSpace(commands.Text()), " ")
		var code string
		switch name {
		case "telemetry":
			var values map[string]any
			if err = json.Unmarshal([]byte(argument), &values); err == nil {
				code, err = d.telemetry(values)
			}
		case "heartbeat":
			code, err = d.heartbeat()
		case "rebind":
			err = nat.rebind()
		default:
			err = fmt.Errorf("unknown command %q", name)
		}
		result := event{"event": "result", "command": name, "code": code}
		if err != nil {
			result["error"] = err.Error()
		}
		emit(result)
	}
	return commands.Err()
}

func (d *device) telemetry(values map[string]any) (string, error) {
	body, err := cbor.Marshal(values)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	response, err := d.conn.Post(ctx, "/dp", message.AppCBOR, bytes.NewReader(body))
	return responseCode(response, err)
}

func (d *device) heartbeat() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	response, err := d.conn.Post(ctx, "/hb", message.TextPlain, nil)
	return responseCode(response, err)
}

func responseCode(response *pool.Message, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return response.Code().String(), nil
}

// handle answers the requests that Anchor sends to run a task.
func (d *device) handle(w *responsewriter.ResponseWriter[*client.Conn], request *pool.Message) {
	path, err := request.Path()
	if err != nil {
		_ = w.SetResponse(codes.BadRequest, message.TextPlain, nil)
		return
	}
	body, _ := request.ReadBody()
	emit(event{"event": "request", "method": request.Code().String(), "path": path})
	time.Sleep(responseTime)

	if request.Code() == codes.PUT && path == "/firmware" {
		var update struct {
			Task int64  `cbor:"task"`
			URL  string `cbor:"url"`
		}
		if err := cbor.Unmarshal(body, &update); err != nil {
			_ = w.SetResponse(codes.BadRequest, message.TextPlain, nil)
			return
		}
		_ = w.SetResponse(codes.Changed, message.TextPlain, nil)
		go d.update(update.Task, update.URL)
		return
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	value, known := d.resources[path]
	switch {
	case !known:
		_ = w.SetResponse(codes.NotFound, message.TextPlain, nil)
	case request.Code() == codes.GET:
		encoded, _ := cbor.Marshal(value)
		_ = w.SetResponse(codes.Content, message.AppCBOR, bytes.NewReader(encoded))
	case request.Code() == codes.PUT:
		if err := cbor.Unmarshal(body, &value); err != nil {
			_ = w.SetResponse(codes.BadRequest, message.TextPlain, nil)
			return
		}
		d.resources[path] = value
		_ = w.SetResponse(codes.Changed, message.TextPlain, nil)
	default:
		_ = w.SetResponse(codes.MethodNotAllowed, message.TextPlain, nil)
	}
}

// update downloads the firmware, then reports the result and the new version.
func (d *device) update(taskID int64, url string) {
	version, err := download(url)
	time.Sleep(installTime)
	status := map[string]any{"status": "success"}
	if err != nil {
		status = map[string]any{"status": "failure", "msg": err.Error()}
	}
	body, _ := cbor.Marshal(status)
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	response, putErr := d.conn.Put(ctx, fmt.Sprintf("/tasks/%d/status", taskID), message.AppCBOR, bytes.NewReader(body))
	code, putErr := responseCode(response, putErr)
	if err == nil && version != "" {
		_, putErr = d.telemetry(map[string]any{"firmware": version})
	}
	result := event{"event": "firmware", "version": version, "code": code}
	if err := errors.Join(err, putErr); err != nil {
		result["error"] = err.Error()
	}
	emit(result)
}

func download(url string) (string, error) {
	response, err := (&http.Client{Timeout: requestTimeout}).Get(url)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("firmware download returned status %d", response.StatusCode)
	}
	return sim.FirmwareImageVersion(response.Body)
}

// relay sits between the device and the frontend like a NAT. rebind gives the
// device a new public port without the device noticing.
type relay struct {
	inside *net.UDPConn
	server *net.UDPAddr

	mu      sync.Mutex
	outside *net.UDPConn
	device  *net.UDPAddr
}

func newRelay(server string) (*relay, error) {
	serverAddr, err := net.ResolveUDPAddr("udp4", server)
	if err != nil {
		return nil, err
	}
	inside, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	r := &relay{inside: inside, server: serverAddr}
	if err := r.rebind(); err != nil {
		_ = inside.Close()
		return nil, err
	}
	go r.forwardFromDevice()
	return r, nil
}

func (r *relay) address() *net.UDPAddr { return r.inside.LocalAddr().(*net.UDPAddr) }

func (r *relay) rebind() error {
	outside, err := net.DialUDP("udp4", nil, r.server)
	if err != nil {
		return err
	}
	r.mu.Lock()
	previous := r.outside
	r.outside = outside
	r.mu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	go r.forwardFromServer(outside)
	return nil
}

func (r *relay) forwardFromDevice() {
	buffer := make([]byte, 64<<10)
	for {
		n, from, err := r.inside.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		r.mu.Lock()
		r.device = from
		_, _ = r.outside.Write(buffer[:n])
		r.mu.Unlock()
	}
}

func (r *relay) forwardFromServer(outside *net.UDPConn) {
	buffer := make([]byte, 64<<10)
	for {
		n, err := outside.Read(buffer)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// An ICMP error, for example while the frontend restarts.
			time.Sleep(10 * time.Millisecond)
			continue
		}
		r.mu.Lock()
		device := r.device
		r.mu.Unlock()
		if device != nil {
			_, _ = r.inside.WriteToUDP(buffer[:n], device)
		}
	}
}

func (r *relay) close() {
	_ = r.inside.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.outside.Close()
}
