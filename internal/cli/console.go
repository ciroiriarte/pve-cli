package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/ciroiriarte/pve-cli/internal/domain"
	"github.com/ciroiriarte/pve-cli/internal/protocol"
	"github.com/ciroiriarte/pve-cli/internal/provider"
)

// wsConn is the subset of *websocket.Conn the console bridge needs (so it can
// be faked in tests).
type wsConn interface {
	ReadMessage() (int, []byte, error)
	WriteMessage(messageType int, data []byte) error
	Close() error
}

// consoleQuit is the key that detaches the console (Ctrl-]).
const consoleQuit = 0x1d

// frame encodes terminal input using Proxmox's termproxy wire format: data is
// sent as "0:<bytelen>:<bytes>" (output from the server arrives raw).
func frame(b []byte) []byte {
	return []byte(fmt.Sprintf("0:%d:%s", len(b), b))
}

// termproxyParams builds the termproxy request. Only the VM endpoint takes
// `serial`; the container one rejects any extra parameter.
func termproxyParams(kind domain.GuestKind, serial int) url.Values {
	if kind == domain.KindCT {
		return nil
	}
	return url.Values{"serial": {fmt.Sprintf("serial%d", serial)}}
}

// consoleLogin performs the termproxy auth handshake. It returns any console
// output that arrived in the same message as the server's "OK".
func consoleLogin(conn wsConn, user, ticket string) ([]byte, error) {
	if err := conn.WriteMessage(websocket.TextMessage, []byte(user+":"+ticket+"\n")); err != nil {
		return nil, fmt.Errorf("console auth: %w", err)
	}
	_, msg, err := conn.ReadMessage()
	if err != nil {
		return nil, fmt.Errorf("console auth: %w", err)
	}
	output, ok := bytes.CutPrefix(msg, []byte("OK"))
	if !ok {
		return nil, fmt.Errorf("console authentication rejected: %q", msg)
	}
	return output, nil
}

// consoleTokenHint explains a failed login under token auth. Older servers
// accept the websocket, then drop it when the user is a token (Proxmox #6079).
// What counts is the node serving the API, which reaches the guest over SSH.
// The package versions aren't readable with every token, so the login is tried
// first rather than checked up front.
func consoleTokenHint(authType string, err error) error {
	if err == nil || authType != "token" {
		return err
	}
	return fmt.Errorf("%w\nthe server may be too old for API tokens here: console access with one needs qemu-server 9.1.7 (VMs) or pve-container 6.1.3 (containers) or newer on the server pc connects to; on older ones log in with a password: `pc auth login --user`", err)
}

// runConsole bridges in<->conn<->out until EOF, the quit byte, or a websocket
// error. It is transport-agnostic for testability.
func runConsole(conn wsConn, in io.Reader, out io.Writer, cols, rows int) error {
	if cols > 0 && rows > 0 {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("2:%d:%d:", cols, rows)))
	}

	done := make(chan error, 2)
	go func() { // server output -> local out (raw)
		for {
			_, m, err := conn.ReadMessage()
			if err != nil {
				done <- err
				return
			}
			if _, err := out.Write(m); err != nil {
				done <- err
				return
			}
		}
	}()
	go func() { // local input -> framed -> server, until quit byte / EOF
		buf := make([]byte, 4096)
		for {
			n, err := in.Read(buf)
			if n > 0 {
				data := buf[:n]
				if i := bytes.IndexByte(data, consoleQuit); i >= 0 {
					if i > 0 {
						_ = conn.WriteMessage(websocket.TextMessage, frame(data[:i]))
					}
					done <- nil
					return
				}
				if err := conn.WriteMessage(websocket.TextMessage, frame(data)); err != nil {
					done <- err
					return
				}
			}
			if err != nil {
				done <- err
				return
			}
		}
	}()
	err := <-done
	if err == io.EOF {
		return nil
	}
	return err
}

func newGuestConsoleCmd(a *app, spec guestSpec) *cobra.Command {
	var node string
	var serial int
	cmd := &cobra.Command{
		Use:   "console <vmid>",
		Short: fmt.Sprintf("Attach to a %s serial console (Ctrl-] to quit)", spec.label),
		Long: "Opens an interactive console over a websocket (termproxy). A VM must have a\n" +
			"serial port configured (e.g. `--set serial0=socket`); a container needs no\n" +
			"setup. PVE provider only. API tokens need qemu-server 9.1.7 (VMs) or\n" +
			"pve-container 6.1.3 (containers) or newer on the server pc connects to;\n" +
			"older ones only accept a password login. Ctrl-] detaches.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			if p.Name() != "pve" {
				return fmt.Errorf("console is only available with the pve provider (not %s)", p.Name())
			}
			if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
				return fmt.Errorf("console requires an interactive terminal (stdin/stdout must be a TTY)")
			}
			g, err := resolveGuest(cmd.Context(), p, spec, args[0], node)
			if err != nil {
				return err
			}

			if g.Kind == domain.KindCT && cmd.Flags().Changed("serial") {
				return fmt.Errorf("--serial applies to VMs only; %d is a container", g.VMID)
			}

			// 1. acquire a termproxy ticket
			tp := termproxyParams(g.Kind, serial)
			body, err := p.Raw(cmd.Context(), "POST",
				fmt.Sprintf("/nodes/%s/%s/%d/termproxy", g.Node, kindEndpoint(g.Kind), g.VMID), tp)
			if err != nil {
				return err
			}
			var t struct {
				Ticket string `json:"ticket"`
				Port   any    `json:"port"`
				User   string `json:"user"`
			}
			if err := protocol.DecodeData(body, &t); err != nil {
				return fmt.Errorf("termproxy: %w", err)
			}

			// 2. open the websocket to the guest's vncwebsocket
			cl, err := provider.NewClient(a.settings, a.debug)
			if err != nil {
				return err
			}
			q := url.Values{"port": {fmt.Sprintf("%v", t.Port)}, "vncticket": {t.Ticket}}
			conn, err := cl.DialWebsocket(cmd.Context(),
				fmt.Sprintf("/nodes/%s/%s/%d/vncwebsocket", g.Node, kindEndpoint(g.Kind), g.VMID), q)
			if err != nil {
				return err
			}

			// 3. log in, then raw local terminal + bridge. Defer order matters (LIFO): register
			// Restore first, then Close, so Close runs first on exit — the output
			// goroutine stops before the terminal is restored (no stray frame).
			output, err := consoleLogin(conn, t.User, t.Ticket)
			if err != nil {
				conn.Close()
				return consoleTokenHint(a.settings.AuthType, err)
			}
			fmt.Fprintf(stderrWriter(), "connected to %s %d serial console — press Ctrl-] to quit\n", spec.label, g.VMID)
			fd := int(os.Stdin.Fd())
			oldState, err := term.MakeRaw(fd)
			if err != nil {
				conn.Close()
				return err
			}
			defer term.Restore(fd, oldState)
			defer conn.Close()
			_, _ = os.Stdout.Write(output)
			cols, rows, _ := term.GetSize(int(os.Stdout.Fd()))
			return runConsole(conn, os.Stdin, os.Stdout, cols, rows)
		},
	}
	cmd.Flags().StringVar(&node, "node", "", "node hosting the guest")
	cmd.Flags().IntVar(&serial, "serial", 0, "serial port index (serialN, VMs only)")
	return cmd
}
