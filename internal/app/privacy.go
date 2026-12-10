package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/Azd325/router-axi/internal/tr064"
)

// hidden is the one shape of a withheld value, in compact and JSON output. Empty
// and absent values stay as they are, so "unknown" never reads as "withheld".
const hidden = "<hidden>"

// reveals is the only test for an explicit request: the flag, or the private
// column named in --fields.
func (o options) reveals(column string) bool {
	return o.showPrivate || slices.Contains(o.fields, column)
}

// summarizes reports whether a list command prints counts instead of rows.
// Naming any column asks for rows; unnamed private columns stay hidden in them.
func (o options) summarizes(rows int) bool {
	return rows > 0 && !o.showPrivate && len(o.fields) == 0
}

func showPrivateCommand(opts options) bool {
	switch opts.command {
	case "", "status", "overview", "calls", "event-log", "devices", "leases", "dhcp", "guest", "forwards", "account":
		return true
	case "wan":
		return opts.action != "reconnect"
	case "wifi":
		return opts.action == ""
	}
	return false
}

// revealHint repeats the invocation with --show-private, so that following it
// changes nothing but what is hidden.
func revealHint(opts options) string {
	command := cmp.Or(opts.command, "status")
	args := command
	if opts.action != "" {
		args += " " + opts.action
	}
	if opts.ipSet {
		args += " --ip " + opts.ip.String()
	}
	if opts.group != "" {
		args += " --group " + opts.group
	}
	if opts.flags["--limit"] {
		args += " --limit " + strconv.Itoa(opts.limit)
	}
	if opts.all {
		args += " --all"
	}
	return commandHint(args+" --show-private", opts.host, opts.fields)
}

type redaction struct {
	opts options
	// hid records that at least one value was withheld.
	hid bool
}

func (r *redaction) text(column, value string) string {
	if value == "" || r.opts.reveals(column) {
		return value
	}
	// --fields prints only the named columns, so a withheld value never shows.
	r.hid = r.hid || len(r.opts.fields) == 0
	return hidden
}

func (r *redaction) pointer(column string, value *string) *string {
	if value == nil {
		return nil
	}
	text := r.text(column, *value)
	return &text
}

func (r *redaction) list(column string, values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = r.text(column, value)
	}
	return result
}

func redactRows[T any](rows []T, redact func(*T)) []T {
	if rows == nil {
		return nil
	}
	result := slices.Clone(rows)
	for i := range result {
		redact(&result[i])
	}
	return result
}

// redact returns a copy of a command result with every private value that was
// not requested replaced. The second result reports whether anything was hidden.
// Event-log text is free text and is handled by redactEventLog.
func redact(value any, opts options) (any, bool) {
	r := &redaction{opts: opts}
	status := func(v *tr064.Status) { v.Serial = r.text("serial", v.Serial) }
	wan := func(v *tr064.WAN) { v.ExternalIP = r.text("external_ip", v.ExternalIP) }
	switch v := value.(type) {
	case tr064.Status:
		status(&v)
		value = v
	case tr064.WAN:
		wan(&v)
		value = v
	case tr064.Overview:
		status(&v.Router)
		wan(&v.WAN)
		value = v
	case tr064.WANDetail:
		v.DNSServers = r.list("dns_servers", v.DNSServers)
		value = v
	case tr064.DHCP:
		v.AddressRangeStart = r.pointer("address_range_start", v.AddressRangeStart)
		v.AddressRangeEnd = r.pointer("address_range_end", v.AddressRangeEnd)
		v.Routers = r.list("routers", v.Routers)
		v.DNSServers = r.list("dns_servers", v.DNSServers)
		v.DomainName = r.pointer("domain_name", v.DomainName)
		value = v
	case tr064.Account:
		v.Username = r.text("username", v.Username)
		value = v
	case tr064.DeviceDetail:
		v.Name = r.text("name", v.Name)
		v.IPAddress = r.text("ip_address", v.IPAddress)
		v.MACAddress = r.text("mac_address", v.MACAddress)
		value = v
	case callResult:
		v.Calls = redactRows(v.Calls, func(c *tr064.Call) {
			c.Remote = r.text("remote", c.Remote)
			c.Name = r.text("name", c.Name)
			c.Device = r.text("device", c.Device)
		})
		value = v
	case deviceResult:
		v.Devices = redactRows(v.Devices, func(d *tr064.Device) {
			d.Name = r.text("name", d.Name)
			d.IPAddress = r.text("ip_address", d.IPAddress)
			d.MACAddress = r.text("mac_address", d.MACAddress)
		})
		value = v
	case leaseResult:
		v.Leases = redactRows(v.Leases, func(l *tr064.Lease) {
			l.Name = r.text("name", l.Name)
			l.IPAddress = r.text("ip_address", l.IPAddress)
			l.MACAddress = r.text("mac_address", l.MACAddress)
		})
		value = v
	case forwardResult:
		v.Forwards = redactRows(v.Forwards, func(f *tr064.Forward) {
			f.InternalClient = r.text("internal_client", f.InternalClient)
			f.Description = r.text("description", f.Description)
			f.RemoteHost = r.text("remote_host", f.RemoteHost)
		})
		value = v
	case wifiResult:
		v.Radios = redactRows(v.Radios, func(radio *tr064.Radio) { radio.SSID = r.text("ssid", radio.SSID) })
		value = v
	case guestResult:
		v.Guests = redactRows(v.Guests, func(g *tr064.GuestNetwork) { g.SSID = r.text("ssid", g.SSID) })
		value = v
	}
	return value, r.hid
}

type hostCount struct {
	Active        bool   `json:"active"`
	InterfaceType string `json:"interface_type"`
	Count         int    `json:"count"`
}

type callCount struct {
	Direction string `json:"direction"`
	Count     int    `json:"count"`
}

type forwardCount struct {
	Enabled  bool   `json:"enabled"`
	Protocol string `json:"protocol"`
	Count    int    `json:"count"`
}

type deviceSummary struct {
	Devices string      `json:"devices"`
	Total   int         `json:"total"`
	Summary []hostCount `json:"summary"`
	Next    string      `json:"next"`
}

type leaseSummary struct {
	Leases  string      `json:"leases"`
	Total   int         `json:"total"`
	Summary []hostCount `json:"summary"`
	Next    string      `json:"next"`
}

type callSummary struct {
	Calls   string      `json:"calls"`
	Total   int         `json:"total"`
	Summary []callCount `json:"summary"`
	Next    string      `json:"next"`
}

type forwardSummary struct {
	Forwards string         `json:"forwards"`
	Total    int            `json:"total"`
	Summary  []forwardCount `json:"summary"`
	Next     string         `json:"next"`
}

// countBy groups rows and orders the groups so output stays deterministic.
func countBy[T any, K comparable](rows []T, key func(T) K, compare func(K, K) int) ([]K, map[K]int) {
	counts := map[K]int{}
	keys := []K{}
	for _, row := range rows {
		k := key(row)
		if counts[k] == 0 {
			keys = append(keys, k)
		}
		counts[k]++
	}
	slices.SortFunc(keys, compare)
	return keys, counts
}

func compareBool(a, b bool) int { return cmp.Compare(strconv.FormatBool(a), strconv.FormatBool(b)) }

func countHosts[T any](rows []T, key func(T) hostCount) []hostCount {
	keys, counts := countBy(rows, key, func(a, b hostCount) int {
		return cmp.Or(compareBool(a.Active, b.Active), cmp.Compare(a.InterfaceType, b.InterfaceType))
	})
	for i, k := range keys {
		keys[i].Count = counts[k]
	}
	return keys
}

func summarizeDevices(devices []tr064.Device, opts options) deviceSummary {
	counts := countHosts(devices, func(d tr064.Device) hostCount {
		return hostCount{Active: d.Active, InterfaceType: d.InterfaceType}
	})
	return deviceSummary{Devices: hidden, Total: len(devices), Summary: counts, Next: revealHint(opts)}
}

func summarizeLeases(leases []tr064.Lease, opts options) leaseSummary {
	counts := countHosts(leases, func(l tr064.Lease) hostCount {
		return hostCount{Active: l.Active, InterfaceType: l.InterfaceType}
	})
	return leaseSummary{Leases: hidden, Total: len(leases), Summary: counts, Next: revealHint(opts)}
}

func summarizeCalls(calls []tr064.Call, opts options) callSummary {
	keys, counts := countBy(calls, func(c tr064.Call) string { return c.Direction }, cmp.Compare[string])
	summary := make([]callCount, len(keys))
	for i, k := range keys {
		summary[i] = callCount{Direction: k, Count: counts[k]}
	}
	return callSummary{Calls: hidden, Total: len(calls), Summary: summary, Next: revealHint(opts)}
}

func summarizeForwards(forwards []tr064.Forward, opts options) forwardSummary {
	keys, counts := countBy(forwards, func(f tr064.Forward) forwardCount {
		return forwardCount{Enabled: f.Enabled, Protocol: f.Protocol}
	}, func(a, b forwardCount) int {
		return cmp.Or(compareBool(a.Enabled, b.Enabled), cmp.Compare(a.Protocol, b.Protocol))
	})
	for i, k := range keys {
		keys[i].Count = counts[k]
	}
	return forwardSummary{Forwards: hidden, Total: len(forwards), Summary: keys, Next: revealHint(opts)}
}

type listSummary interface{ writeCompact(io.Writer) error }

func writeSummary(w io.Writer, list string, total int, columns string, rows []string, next string) error {
	if _, err := fmt.Fprintf(w, "%s: %s\ntotal: %d\nsummary[%d]{%s}:\n", list, hidden, total, len(rows), columns); err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := fmt.Fprintf(w, "  %s\n", row); err != nil {
			return err
		}
	}
	return writeNext(w, next)
}

func hostRows(counts []hostCount) []string {
	rows := make([]string, len(counts))
	for i, c := range counts {
		rows[i] = fmt.Sprintf("%t,%s,%d", c.Active, tableCell(toon(c.InterfaceType)), c.Count)
	}
	return rows
}

func (s deviceSummary) writeCompact(w io.Writer) error {
	return writeSummary(w, "devices", s.Total, "active,interface_type,count", hostRows(s.Summary), s.Next)
}

func (s leaseSummary) writeCompact(w io.Writer) error {
	return writeSummary(w, "leases", s.Total, "active,interface_type,count", hostRows(s.Summary), s.Next)
}

func (s callSummary) writeCompact(w io.Writer) error {
	rows := make([]string, len(s.Summary))
	for i, c := range s.Summary {
		rows[i] = fmt.Sprintf("%s,%d", tableCell(toon(c.Direction)), c.Count)
	}
	return writeSummary(w, "calls", s.Total, "direction,count", rows, s.Next)
}

func (s forwardSummary) writeCompact(w io.Writer) error {
	rows := make([]string, len(s.Summary))
	for i, c := range s.Summary {
		rows[i] = fmt.Sprintf("%t,%s,%d", c.Enabled, tableCell(toon(c.Protocol)), c.Count)
	}
	return writeSummary(w, "forwards", s.Total, "enabled,protocol,count", rows, s.Next)
}

// unreadNamesError is a failed read of the names event-log must replace. The
// command prints no line then, because it could print a name.
type unreadNamesError struct{ err error }

func (e *unreadNamesError) Error() string { return e.err.Error() }
func (e *unreadNamesError) Unwrap() error { return e.err }

// routerNames reads the names the router reports. A router without one of these
// services reports no name of that kind; any other failure is returned.
func routerNames(ctx context.Context, reader Reader, username string) ([]logName, error) {
	names := []logName{{username, "<user>"}}
	unread := func(err error) bool {
		var protocolErr *tr064.Error
		return err != nil && (!errors.As(err, &protocolErr) || protocolErr.Kind != "unsupported")
	}
	devices, err := reader.Devices(ctx)
	if unread(err) {
		return nil, &unreadNamesError{err}
	}
	for _, device := range devices {
		names = append(names, logName{device.Name, "<device>"})
	}
	account, err := reader.Account(ctx)
	if unread(err) {
		return nil, &unreadNamesError{err}
	}
	names = append(names, logName{account.Username, "<user>"})
	radios, err := reader.WiFi(ctx)
	if unread(err) {
		return nil, &unreadNamesError{err}
	}
	for _, radio := range radios {
		names = append(names, logName{radio.SSID, "<wifi-name>"})
	}
	return names, nil
}
