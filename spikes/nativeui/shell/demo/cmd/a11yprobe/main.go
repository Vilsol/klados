// Command a11yprobe shows what a screen reader on Linux would get from a
// go-gui window. It starts a private D-Bus daemon (no service activation,
// an abstract socket, never the session bus), stands in for the
// accessibility bus launcher (org.a11y.Bus.GetAddress answers with the
// same private bus) and for the AT-SPI registry (Socket.Embed records the
// application go-gui embeds), and once the application has embedded it
// walks the accessible tree twice: the way AT-SPI clients read it
// (libatspi, which Orca uses: Name and ChildCount are D-Bus properties,
// GetChildren, GetInterfaces) and through the methods go-gui exports
// (GetName, GetChildCount, GetChildAtIndex). Run the application with
// DBUS_SESSION_BUS_ADDRESS set to the address the probe writes.
//
//	a11yprobe -addr-file F -out tree.txt [-wait 20s] [-max 400]
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:abstract=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

type launcher struct{ addr string }

func (l launcher) GetAddress() (string, *dbus.Error) { return l.addr, nil }

type registry struct {
	plug chan [2]any
	sig  chan string
}

// Embed takes the plug as any D-Bus value: the AT-SPI spec says (so),
// and the probe records what go-gui actually sends.
func (r registry) Embed(msg dbus.Message, plug []any) (struct {
	Name string
	Path dbus.ObjectPath
}, *dbus.Error) {
	sig := msg.Headers[dbus.FieldSignature].String()
	var p [2]any
	for i, v := range plug {
		if i > 1 {
			break
		}
		if vv, ok := v.(dbus.Variant); ok {
			v = vv.Value()
		}
		p[i] = v
	}
	select {
	case r.sig <- sig:
	default:
	}
	select {
	case r.plug <- p:
	default:
	}
	return struct {
		Name string
		Path dbus.ObjectPath
	}{"org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root"}, nil
}

func main() {
	addrFile := flag.String("addr-file", "", "write the bus address here")
	out := flag.String("out", "", "write the report here (default stdout)")
	wait := flag.Duration("wait", 20*time.Second, "time between the embed and the walk")
	limit := flag.Int("max", 400, "nodes to walk at most")
	registryd := flag.String("registryd", "", "run this real at-spi2-registryd on the private bus instead of the stand-in registry, and report whether the application stays embedded")
	flag.Parse()

	dir, err := os.MkdirTemp("", "a11yprobe-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	cfg := dir + "/bus.conf"
	if err := os.WriteFile(cfg, fmt.Appendf(nil, busConfig, fmt.Sprintf("klados-a11yprobe-%d", os.Getpid())), 0o600); err != nil {
		log.Fatal(err)
	}
	daemon := exec.Command("dbus-daemon", "--config-file="+cfg, "--nofork", "--print-address")
	daemon.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	pipe, _ := daemon.StdoutPipe()
	if err := daemon.Start(); err != nil {
		log.Fatal(err)
	}
	defer func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }()
	addr, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil {
		log.Fatal(err)
	}
	addr = strings.TrimSpace(addr)
	conn, err := dbus.Connect(addr)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	plug := make(chan [2]any, 1)
	sigs := make(chan string, 1)
	must := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	must(conn.Export(launcher{addr}, "/org/a11y/bus", "org.a11y.Bus"))
	names := []string{"org.a11y.Bus"}
	if *registryd == "" {
		must(conn.Export(registry{plug, sigs}, "/org/a11y/atspi/accessible/root", "org.a11y.atspi.Socket"))
		names = append(names, "org.a11y.atspi.Registry")
	} else {
		reg := exec.Command(*registryd)
		reg.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DBUS_SESSION_BUS_ADDRESS=" + addr, "AT_SPI_BUS_ADDRESS=" + addr}
		reg.Stdout, reg.Stderr = os.Stderr, os.Stderr
		must(reg.Start())
		defer func() { _ = reg.Process.Kill(); _ = reg.Wait() }()
	}
	for _, n := range names {
		if _, err := conn.RequestName(n, dbus.NameFlagDoNotQueue); err != nil {
			log.Fatal(err)
		}
	}
	if *addrFile != "" {
		must(os.WriteFile(*addrFile, []byte(addr), 0o600))
	}
	fmt.Fprintln(os.Stderr, "a11yprobe: bus ready")

	if *registryd != "" {
		realRegistry(conn, *out, *wait)
		return
	}
	var p [2]any
	select {
	case p = <-plug:
	case <-time.After(180 * time.Second):
		log.Fatal("no application embedded within 180 s")
	}
	sig := <-sigs
	app, _ := p[0].(string)
	root, _ := p[1].(dbus.ObjectPath)
	fmt.Fprintf(os.Stderr, "a11yprobe: %s embedded %s with signature %s (the spec's is (so)); walking in %s\n", app, root, sig, *wait)
	time.Sleep(*wait)

	w := os.Stdout
	if *out != "" {
		f, err := os.Create(*out)
		must(err)
		defer f.Close()
		w = f
	}
	fmt.Fprintf(w, "Socket.Embed arrived with argument signature %s; the AT-SPI registry (at-spi2-registryd) expects (so).\n", sig)
	report(w, conn, app, root, *limit)
}

func report(w *os.File, conn *dbus.Conn, app string, root dbus.ObjectPath, limit int) {
	obj := conn.Object(app, root)
	fmt.Fprintf(w, "application %s, root %s\n\n", app, root)

	fmt.Fprintln(w, "== As an AT-SPI client (libatspi, Orca) reads it")
	try := func(what string, err error, v any) {
		if err != nil {
			fmt.Fprintf(w, "  %-46s FAILS: %v\n", what, err)
		} else {
			fmt.Fprintf(w, "  %-46s ok: %v\n", what, v)
		}
	}
	for _, prop := range []string{"Name", "Description", "ChildCount", "Parent", "Locale", "AccessibleId"} {
		v, err := obj.GetProperty("org.a11y.atspi.Accessible." + prop)
		try("property Accessible."+prop, err, v.Value())
	}
	var ifaces []string
	try("Accessible.GetInterfaces()", obj.Call("org.a11y.atspi.Accessible.GetInterfaces", 0).Store(&ifaces), ifaces)
	var kids []struct {
		Name string
		Path dbus.ObjectPath
	}
	try("Accessible.GetChildren()", obj.Call("org.a11y.atspi.Accessible.GetChildren", 0).Store(&kids), len(kids))
	var role uint32
	try("Accessible.GetRole()", obj.Call("org.a11y.atspi.Accessible.GetRole", 0).Store(&role), role)
	var attrs map[string]string
	try("Accessible.GetAttributes()", obj.Call("org.a11y.atspi.Accessible.GetAttributes", 0).Store(&attrs), attrs)
	try("property Application.ToolkitName", propErr(conn.Object(app, root), "org.a11y.atspi.Application.ToolkitName"), "")
	var items []any
	try("Cache.GetItems() on /org/a11y/atspi/cache", conn.Object(app, "/org/a11y/atspi/cache").Call("org.a11y.atspi.Cache.GetItems", 0).Store(&items), len(items))

	fmt.Fprintln(w, "\n== The tree through go-gui's own methods (GetChildCount, GetChildAtIndex, GetName, GetRoleName, GetState)")
	n := 0
	stats := map[string]int{}
	unnamed := 0
	var walk func(path dbus.ObjectPath, depth int)
	walk = func(path dbus.ObjectPath, depth int) {
		if n >= limit {
			return
		}
		n++
		o := conn.Object(app, path)
		var name, roleName string
		var count int32
		var state []uint32
		_ = o.Call("org.a11y.atspi.Accessible.GetName", 0).Store(&name)
		_ = o.Call("org.a11y.atspi.Accessible.GetRoleName", 0).Store(&roleName)
		_ = o.Call("org.a11y.atspi.Accessible.GetState", 0).Store(&state)
		_ = o.Call("org.a11y.atspi.Accessible.GetChildCount", 0).Store(&count)
		stats[roleName]++
		if name == "" {
			unnamed++
		}
		var x, y, wd, ht int32
		_ = o.Call("org.a11y.atspi.Component.GetExtents", 0, uint32(0)).Store(&x, &y, &wd, &ht)
		st := uint32(0)
		if len(state) > 0 {
			st = state[0]
		}
		fmt.Fprintf(w, "%s%s %q  [%d children, %dx%d at %d,%d, state %08x]\n", strings.Repeat("  ", depth), roleName, name, count, wd, ht, x, y, st)
		for i := int32(0); i < count; i++ {
			var bus string
			var cp dbus.ObjectPath
			if err := o.Call("org.a11y.atspi.Accessible.GetChildAtIndex", 0, i).Store(&bus, &cp); err != nil {
				fmt.Fprintf(w, "%s  child %d: %v\n", strings.Repeat("  ", depth), i, err)
				continue
			}
			walk(cp, depth+1)
		}
	}
	walk(root, 0)
	fmt.Fprintf(w, "\n== Summary: %d nodes walked (limit %d), %d without a name; by role: %v\n", n, limit, unnamed, stats)
}

func propErr(o dbus.BusObject, prop string) error {
	_, err := o.GetProperty(prop)
	return err
}

// realRegistry waits, then asks at-spi2-registryd what is embedded, the
// way a screen reader finds applications.
func realRegistry(conn *dbus.Conn, out string, wait time.Duration) {
	fmt.Fprintf(os.Stderr, "a11yprobe: real registry; reading it in %s\n", wait)
	time.Sleep(wait)
	w := os.Stdout
	if out != "" {
		f, err := os.Create(out)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		w = f
	}
	reg := conn.Object("org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root")
	var names []string
	_ = conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names)
	fmt.Fprintf(w, "names on the accessibility bus: %v\n", names)
	cc, err := reg.GetProperty("org.a11y.atspi.Accessible.ChildCount")
	fmt.Fprintf(w, "registry root ChildCount: %v (err %v)\n", cc.Value(), err)
	var kids []struct {
		Name string
		Path dbus.ObjectPath
	}
	err = reg.Call("org.a11y.atspi.Accessible.GetChildren", 0).Store(&kids)
	fmt.Fprintf(w, "registry root GetChildren: %v (err %v)\n", kids, err)
	for _, k := range kids {
		o := conn.Object(k.Name, k.Path)
		v, err := o.GetProperty("org.a11y.atspi.Accessible.Name")
		fmt.Fprintf(w, "  %s %s Name property: %v (err %v)\n", k.Name, k.Path, v.Value(), err)
	}
}
