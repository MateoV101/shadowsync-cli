package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

const (
	apiPort     = "8443"
	loginPort   = "8444"
	consolePort = "8445"
)

func serverURL(in string) (string, error) {
	in = strings.TrimSpace(in)
	if !strings.Contains(in, "://") {
		in = "https://" + in
	}
	u, err := url.Parse(in)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("server must be a host name or address, like ss.example.com or https://10.0.0.2")
	}
	port := u.Port()
	switch port {
	case "", apiPort, consolePort, "443":
		port = loginPort
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host + ":" + port, nil
}

func serverName(public string) string {
	u, err := url.Parse(public)
	if err != nil {
		return public
	}
	if u.Port() == loginPort {
		return u.Hostname()
	}
	return u.Host
}

func consoleURLFor(public string) string {
	u, err := url.Parse(public)
	if err != nil {
		return public
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host + ":" + consolePort
}

func apiURLFor(public string) (string, error) {
	u, err := url.Parse(public)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("server URL must look like https://host:8444")
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host + ":" + apiPort, nil
}

func cmdLogin(ctx context.Context, args []string) error {
	fs := newFlags("login")
	api := fs.String("api", "", "API URL (default: same host, port 8443)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 2 {
		return extraArgs("login", fs.Args()[2:])
	}
	server, key := fs.Arg(0), fs.Arg(1)
	if key == "" && server != "" {
		key = os.Getenv("SS_DEVICE_CODE")
	}
	if key == "" && interactive() {

		var err error
		if server == "" {
			if server, err = readLine("  Server (host name or address): "); err != nil {
				return err
			}
		}
		fmt.Fprintln(os.Stderr, "  "+dim("Device code: web console → "+addDevice))
		if key, err = readSecret("  Device code (hidden): "); err != nil {
			return err
		}
	}
	if server == "" {
		return usageError("login", "missing <server>: its host name or address, e.g. ss.example.com")
	}
	if key == "" {
		return usageError("login", "missing <code>: create one in the web console under "+addDevice)
	}
	public, err := serverURL(server)
	if err != nil {
		return err
	}
	me, err := doLogin(ctx, public, key, firstNonEmpty(*api, os.Getenv("SS_API_URL")))
	if err != nil {
		return err
	}
	okf("Logged in as %s on %s %s", bold(me.Operator), serverName(public), dim("(device "+shortID(me.Device)+")"))
	fmt.Println()
	printMemberships(me)
	if len(me.Memberships) > 0 {
		fmt.Println()
		nextf("ss open " + me.Memberships[0].Engagement)
	}
	return nil
}

func doLogin(ctx context.Context, public, key, api string) (client.Me, error) {
	key = strings.TrimSpace(key)
	if api == "" {
		var err error
		if api, err = apiURLFor(public); err != nil {
			return client.Me{}, err
		}
	}
	creds, err := client.Login(ctx, public, key)
	if err != nil {
		return client.Me{}, loginError(err)
	}
	p := config.Profile{PublicURL: public, APIURL: api, Operator: creds.Operator, Device: creds.Device}
	if err := config.SaveProfile(p, creds); err != nil {
		return client.Me{}, err
	}
	c, err := client.New(p.APIURL, creds)
	if err != nil {
		return client.Me{}, err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return me, fmt.Errorf("logged in, but the API at %s is unreachable: %w", p.APIURL, err)
	}
	if n := loginVersionNote(me.Versions); n != "" {
		fmt.Fprintln(os.Stderr, accent("!")+" "+n)
	}
	return me, nil
}

func loginVersionNote(b *client.VersionsBrief) string {
	switch {
	case b == nil:
		return ""
	case b.Client.Required:
		return refusalNote(plainVersion(), b.Server, b.MinSS, b.RecommendedSS)
	case b.Client.UpdateAvailable && b.RecommendedSS != "":
		return "ss " + b.RecommendedSS + " is available for this server: run ss update."
	}
	return ""
}

func ensureLogin(ctx context.Context, server, key string) error {
	p, _, perr := config.LoadProfile()
	if key == "" {
		if perr == nil {
			return nil
		}
		key, server = os.Getenv("SS_DEVICE_CODE"), firstNonEmpty(server, os.Getenv("SS_SERVER"))
		if key == "" {
			return perr
		}
	}
	key = strings.TrimSpace(key)
	if server == "" {
		if perr != nil {
			return errors.New("a device code needs a server: set SS_SERVER to its host name, or run ss login <server> <code>")
		}
		server = p.PublicURL
	}
	public, err := serverURL(server)
	if err != nil {
		return err
	}
	me, err := doLogin(ctx, public, key, os.Getenv("SS_API_URL"))
	if err != nil {
		return err
	}
	okf("Logged in as %s on %s", bold(me.Operator), serverName(public))
	return nil
}

func printMemberships(me client.Me) {
	if len(me.Memberships) == 0 {
		fmt.Println(dim("You aren't on any engagement yet. Create one with ") + accent("ss eng create <id>") + dim(", or ask an owner to add you."))
		return
	}
	var rows [][]string
	for _, m := range me.Memberships {
		folder := dim("not on this machine yet")
		if p, ok := vault.Local(m.Engagement); ok {
			folder = p
		}
		rows = append(rows, []string{m.Engagement, roleLabel(m.Role), folder})
	}
	table(os.Stdout, []string{"Engagement", "Role", "Folder"}, rows)
}

const addDevice = "Account → Devices → Add device"

func loginError(err error) error {
	newCode := "Create a new one in the web console (" + addDevice + "), then run ss login <server> <code>."
	switch client.CodeOf(err) {
	case client.CodeEnrollExpired:
		return hintErr("login failed: this device code has expired (codes are valid for a short time).", newCode)
	case client.CodeEnrollUsed:
		return hintErr("login failed: this device code was already used (each code logs in one device, once).", newCode)
	case client.CodeEnrollRevoked:
		return hintErr("login failed: this device code was cancelled, or your account was disabled.", newCode)
	case client.CodeEnrollInvalid:
		return hintErr("login failed: this device code isn't valid (mistyped or incomplete?).", "Copy it again from the web console, or "+strings.ToLower(newCode[:1])+newCode[1:])
	case client.CodeNotDeviceCode:
		return hintErr("login failed: this server only accepts device codes (ssc_...).", newCode)
	case client.CodeRateLimited:
		return hintErr("login failed: too many login attempts.", "Wait a minute, then try again.")
	}
	switch {
	case errors.Is(err, client.ErrMalformedCode):
		return fmt.Errorf("login failed: %w", err)
	case errors.Is(err, client.ErrPinMismatch):
		return hintErr("login failed: "+client.ErrPinMismatch.Error()+".",
			"Check the server name. If it is right, the code wasn't made for this server, or something is intercepting the connection: don't continue.")
	}
	var ue *url.Error
	if errors.As(err, &ue) && unreachable(err) {
		host := ue.URL
		if u, perr := url.Parse(ue.URL); perr == nil {
			host = u.Host
		}
		return hintErr("can't reach "+host+" (the enrollment port). Check the VPN or firewall, or give the full URL with the port.",
			"Server unreachable: "+docsTroubleshooting)
	}
	return fmt.Errorf("login failed: %w", err)
}

const docsTroubleshooting = "https://mateov101.github.io/shadowsync-docs/guide/troubleshooting/#server-unreachable-or-a-certificate-error"

func unreachable(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	var timeout interface{ Timeout() bool }
	return (errors.As(err, &op) && op.Op == "dial") || errors.As(err, &dns) || (errors.As(err, &timeout) && timeout.Timeout())
}

func cmdWhoami(ctx context.Context, args []string) error {
	fs := newFlags("whoami")
	asJSON := fs.Bool("json", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("whoami", fs.Args())
	}
	c, p, err := connect(ctx)
	if err != nil {
		return err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		type membership struct {
			Engagement string `json:"engagement"`
			Role       string `json:"role"`
			Folder     string `json:"folder,omitempty"`
		}
		ms := []membership{}
		for _, m := range me.Memberships {
			f, _ := vault.Local(m.Engagement)
			ms = append(ms, membership{Engagement: m.Engagement, Role: roleLabel(m.Role), Folder: f})
		}
		return printJSON(map[string]any{
			"user":           me.Operator,
			"admin":          me.Admin,
			"server":         serverName(p.PublicURL),
			"device":         me.Device,
			"device_status":  deviceStatus(p, c.Credentials().CertPEM),
			"cert_not_after": me.CertNotAfter,
			"engagements":    ms,
		})
	}
	fmt.Println(bold(me.Operator))
	kv(os.Stdout, [2]string{"server", serverName(p.PublicURL)},
		[2]string{"device", shortID(me.Device) + dim("  "+deviceStatus(p, c.Credentials().CertPEM))})
	fmt.Println()
	printMemberships(me)
	return nil
}

func isTLSAuthErr(err error) bool { return client.IsTLSAuthError(err) }
