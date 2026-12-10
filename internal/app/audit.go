package app

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Azd325/router-axi/internal/tr064"
)

type auditFinding struct {
	Check    string `json:"check"`
	Severity string `json:"severity"`
	State    string `json:"state"`
	Next     string `json:"next"`
}

type auditUnknown struct {
	Check    string `json:"check"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Next     string `json:"next"`
}

type auditResult struct {
	Checks        int            `json:"checks"`
	FindingsCount int            `json:"findings_count"`
	Findings      []auditFinding `json:"findings"`
	Unknown       []auditUnknown `json:"unknown"`
	Passed        []string       `json:"passed"`
}

const (
	codeNotReported  = "value_not_reported"
	codeUnrecognized = "unrecognized_value"
)

// verdict is one rating. A finding outweighs an unknown, and an unknown
// outweighs a pass, so a partly read check can never pass.
type verdict struct {
	// state is set for a finding.
	state string
	// code is set when the setting could not be read.
	code string
	// next overrides the check's command, to name the affected radio.
	next string
}

func flagged(on bool, state string) verdict {
	if on {
		return verdict{state: state}
	}
	return verdict{}
}

func optionalFlagged(value *bool, finding bool, state string) verdict {
	if value == nil {
		return verdict{code: codeNotReported}
	}
	return flagged(*value == finding, state)
}

type audit struct {
	host   string
	result auditResult
	// read records that one router read succeeded; failure keeps the first
	// error for the case that none did.
	read    bool
	failure error
	// stop is a failure that ends reading: the checks still open take it.
	stop error
}

// send skips a read once reading has stopped.
func send[T any](a *audit, read func() (T, error)) (T, error) {
	if a.stop != nil {
		var none T
		return none, a.stop
	}
	return read()
}

// outcome notes one read and returns the rating it forces when it failed.
func (a *audit) outcome(err error) (verdict, bool) {
	if err == nil {
		a.read = true
		return verdict{}, true
	}
	if a.failure == nil {
		a.failure = err
	}
	if a.stop == nil && tr064.EndsReading(err, a.read) {
		a.stop = err
	}
	return verdict{code: protocolError(err, a.host).detail.Code}, false
}

func (a *audit) add(check, severity, command string, v verdict) {
	if v.next != "" {
		command = v.next
	}
	next := commandHint(command, a.host, nil)
	a.result.Checks++
	switch {
	case v.state != "":
		a.result.Findings = append(a.result.Findings, auditFinding{check, severity, v.state, next})
		a.result.FindingsCount++
	case v.code != "":
		a.result.Unknown = append(a.result.Unknown, auditUnknown{check, severity, v.code, next})
	default:
		a.result.Passed = append(a.result.Passed, check)
	}
}

// runAudit returns an error only when no read succeeded.
func runAudit(ctx context.Context, reader Reader, host string) (auditResult, error) {
	a := &audit{host: host, result: auditResult{Findings: []auditFinding{}, Unknown: []auditUnknown{}, Passed: []string{}}}
	a.account(ctx, reader)
	a.exposure(ctx, reader)
	a.forwards(ctx, reader)
	a.wifi(ctx, reader)
	a.guest(ctx, reader)
	a.firmware(ctx, reader)
	if !a.read {
		if a.stop != nil {
			return auditResult{}, a.stop
		}
		return auditResult{}, a.failure
	}
	return a.result, nil
}

func (a *audit) account(ctx context.Context, reader Reader) {
	posture, failures, err := reader.AccountPosture(ctx)
	rate := func(check, severity, key string, rating func() verdict) {
		failure := err
		if failure == nil {
			failure = failures[key]
		}
		v, ok := a.outcome(failure)
		if ok {
			v = rating()
		}
		a.add(check, severity, "account", v)
	}
	rate("default_password", "high", tr064.PostureDefaultPassword, func() verdict {
		return optionalFlagged(posture.DefaultPasswordActive, true, "active")
	})
	rate("anonymous_login", "high", tr064.PostureAnonymousLogin, func() verdict {
		return optionalFlagged(posture.AnonymousLoginEnabled, true, "enabled")
	})
	rate("second_factor", "medium", tr064.PostureSecondFactor, func() verdict {
		return optionalFlagged(posture.SecondFactorEnabled, false, "off")
	})
}

func (a *audit) exposure(ctx context.Context, reader Reader) {
	var exposure tr064.Exposure
	var failures map[string]error
	err := a.stop
	if err == nil {
		exposure, failures, err = reader.ExposureEach(ctx)
	}
	rate := func(check, severity, part string, advertised bool, rating func() verdict) {
		failure := err
		if failure == nil {
			failure = failures[part]
		}
		if failure == nil && !advertised {
			failure = &tr064.Error{Kind: "unsupported", Operation: "exposure"}
		}
		v, ok := a.outcome(failure)
		if ok {
			v = rating()
		}
		a.add(check, severity, "exposure", v)
	}
	remote, local := exposure.Remote, exposure.Local
	rate("remote_access", "high", "remote_access", remote.RemoteAccess != nil, func() verdict {
		return flagged(remote.RemoteAccess.Enabled, "enabled")
	})
	rate("myfritz", "medium", "myfritz", remote.MyFRITZ != nil, func() verdict {
		return flagged(remote.MyFRITZ.Enabled, "enabled")
	})
	rate("upnp", "medium", "upnp", local.UPnP != nil, func() verdict {
		return flagged(local.UPnP.Enabled, "enabled")
	})
	// The router returns no TR-069 enable flag, only what the provider may do.
	rate("tr069", "low", "tr069", local.TR069 != nil, func() verdict {
		if local.TR069.UpgradesManaged {
			return verdict{state: "upgrades_managed"}
		}
		return flagged(local.TR069.PeriodicInformEnabled, "periodic_inform")
	})
	rate("ddns", "low", "ddns", remote.DDNS != nil, func() verdict {
		return flagged(remote.DDNS.Enabled, "enabled")
	})
	rate("webdav", "low", "webdav", local.WebDAV != nil, func() verdict {
		return flagged(local.WebDAV.Enabled, "enabled")
	})
}

func (a *audit) forwards(ctx context.Context, reader Reader) {
	forwards, err := send(a, func() ([]tr064.Forward, error) { return reader.Forwards(ctx) })
	v, ok := a.outcome(err)
	if ok {
		enabled := 0
		for _, forward := range forwards {
			if forward.Enabled {
				enabled++
			}
		}
		v = flagged(enabled > 0, strconv.Itoa(enabled)+" enabled")
	}
	a.add("port_forwards", "medium", "forwards", v)
}

// insecureModes ranks the beacon types that admit a weak client, weakest first.
// The router reports no cipher, so TKIP is covered only as part of WPA.
var insecureModes = []struct{ beacon, state string }{
	{"None", "open"},
	{"OWETrans", "open_owe_transition"},
	{"Basic", "wep"},
	{"WPA", "wpa1"},
	{"WPAand11i", "wpa1_wpa2_mixed"},
}

const encryptionCommand = "wifi --fields service_id,enabled,security_mode"

// wifi rates enabled radios only: a disabled radio admits no client.
func (a *audit) wifi(ctx context.Context, reader Reader) {
	radios, err := send(a, func() ([]tr064.Radio, error) { return reader.WiFi(ctx) })
	failed, ok := a.outcome(err)
	if !ok {
		a.add("wifi_encryption", "high", encryptionCommand, failed)
		// wifi detail needs an instance, and none is known here.
		a.add("wps", "medium", encryptionCommand, failed)
		return
	}
	modes := map[string]bool{}
	var encryption, wps, unreadWPS verdict
	for _, radio := range radios {
		if !radio.Enabled {
			continue
		}
		if radio.SecurityMode == "unknown" {
			encryption.code = codeUnrecognized
		}
		modes[radio.SecurityMode] = true
		suffix := instanceSuffix(radio.ServiceID)
		instance, err := strconv.ParseUint(suffix, 10, 64)
		var status *string
		if err == nil {
			status, err = send(a, func() (*string, error) { return reader.WPSStatus(ctx, instance) })
		}
		next := "wifi detail --instance " + suffix
		v, ok := a.outcome(err)
		switch {
		case !ok:
		case status == nil:
			v = verdict{code: codeNotReported}
		case *status == "unknown":
			v = verdict{code: codeUnrecognized}
		default:
			v = flagged(*status != "off", "enabled")
		}
		v.next = next
		if v.state != "" && wps.state == "" {
			wps = v
		}
		if v.code != "" && unreadWPS.code == "" {
			unreadWPS = v
		}
	}
	for _, mode := range insecureModes {
		if modes[mode.beacon] {
			encryption = verdict{state: mode.state}
			break
		}
	}
	if wps.state == "" {
		wps = unreadWPS
	}
	a.add("wifi_encryption", "high", encryptionCommand, encryption)
	a.add("wps", "medium", "wifi detail", wps)
}

func (a *audit) guest(ctx context.Context, reader Reader) {
	guests, err := send(a, func() ([]tr064.GuestNetwork, error) { return reader.GuestWiFi(ctx) })
	v, ok := a.outcome(err)
	if ok {
		for _, guest := range guests {
			if !guest.Enabled {
				continue
			}
			switch isolation := guest.Configuration.UserIsolation; {
			case isolation == nil:
				v.code = codeNotReported
			case *isolation == "0":
				v.state = "off"
			case *isolation != "1":
				v.code = codeUnrecognized
			}
		}
	}
	a.add("guest_isolation", "medium", "guest", v)
}

func (a *audit) firmware(ctx context.Context, reader Reader) {
	firmware, err := send(a, func() (tr064.Firmware, error) { return reader.Firmware(ctx) })
	failed, ok := a.outcome(err)
	update, automatic := failed, failed
	if ok {
		update = optionalFlagged(firmware.UpdateAvailable, true, "available")
		// AVM documents off, all, important, and notify; notify installs nothing.
		switch mode := firmware.AutoUpdateMode; {
		case mode == nil:
			automatic = verdict{code: codeNotReported}
		case *mode == "off" || *mode == "notify":
			automatic = verdict{state: *mode}
		case *mode != "all" && *mode != "important":
			automatic = verdict{code: codeUnrecognized}
		}
	}
	a.add("firmware_update", "high", "firmware", update)
	a.add("auto_update", "medium", "firmware", automatic)
}

func writeAudit(w io.Writer, result auditResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "checks: %d\nfindings: %d\n", result.Checks, result.FindingsCount)
	row := func(cells ...string) {
		for i := range cells {
			cells[i] = tableCell(toon(cells[i]))
		}
		fmt.Fprintf(&b, "  %s\n", strings.Join(cells, ","))
	}
	if len(result.Findings) > 0 {
		fmt.Fprintf(&b, "findings[%d]{check,severity,state,next}:\n", len(result.Findings))
		for _, f := range result.Findings {
			row(f.Check, f.Severity, f.State, f.Next)
		}
	}
	if len(result.Unknown) > 0 {
		fmt.Fprintf(&b, "unknown[%d]{check,severity,code,next}:\n", len(result.Unknown))
		for _, u := range result.Unknown {
			row(u.Check, u.Severity, u.Code, u.Next)
		}
	}
	fmt.Fprintf(&b, "passed[%d]: %s\n", len(result.Passed), strings.Join(result.Passed, ","))
	_, err := io.WriteString(w, b.String())
	return err
}
