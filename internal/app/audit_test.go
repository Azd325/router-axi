// Intent: the audit rates 15 security settings from existing reads, never
// passes a setting it could not read, and fails only when every read fails
// (approved plan, part audit-command).
package app

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Azd325/router-axi/internal/tr064"
)

func (f fakeReader) AccountPosture(context.Context) (tr064.AccountPosture, map[string]error, error) {
	return tr064.AccountPosture{}, nil, f.err
}

func (f fakeReader) ExposureEach(context.Context) (tr064.Exposure, map[string]error, error) {
	return tr064.Exposure{}, nil, f.err
}

func (f fakeReader) WPSStatus(context.Context, uint64) (*string, error) { return nil, f.err }

func committed(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("../tr064/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// fixture returns a committed fixture with one value changed.
func fixture(t *testing.T, name, old, replacement string) string {
	t.Helper()
	body := committed(t, name)
	if !strings.Contains(body, old) {
		t.Fatalf("%s lacks %q", name, old)
	}
	return strings.ReplaceAll(body, old, replacement)
}

// secureRouter overrides the shared fixtures so that no check has a finding.
func secureRouter(t *testing.T) map[string]string {
	t.Helper()
	wps := fixture(t, "wifi-wps.xml", ">inactive<", ">off<")
	return map[string]string{
		"/remote#GetInfo":                   fixture(t, "exposure-remote-access.xml", "<NewEnabled>1<", "<NewEnabled>0<"),
		"/remote#GetDDNSInfo":               fixture(t, "exposure-ddns.xml", "<NewEnabled>1<", "<NewEnabled>0<"),
		"/myfritz#GetInfo":                  fixture(t, "exposure-myfritz.xml", "<NewEnabled>1<", "<NewEnabled>0<"),
		"/upnp#GetInfo":                     fixture(t, "exposure-upnp.xml", "<NewEnable>1<", "<NewEnable>0<"),
		"/webdav#GetInfo":                   fixture(t, "exposure-webdav.xml", "<NewEnable>1<", "<NewEnable>0<"),
		"/mgmsrv#GetInfo":                   fixture(t, "exposure-management-server.xml", "<NewPeriodicInformEnable>1<", "<NewPeriodicInformEnable>0<"),
		"/user-interface#GetInfo":           fixture(t, "firmware-info.xml", "<NewUpgradeAvailable>1<", "<NewUpgradeAvailable>0<"),
		"/wanip#GetGenericPortMappingEntry": fixture(t, "port-mapping-entry.xml", "<NewEnabled>1<", "<NewEnabled>0<"),
		"/wifi1.xml":                        committed(t, "wifi-detail-scpd.xml"),
		"/wifi2.xml":                        committed(t, "wifi-detail-scpd.xml"),
		"/wifi1#X_AVM-DE_GetWPSInfo":        wps,
		"/wifi2#X_AVM-DE_GetWPSInfo":        wps,
	}
}

func runAuditJSON(t *testing.T, overrides ...map[string]string) auditResult {
	t.Helper()
	code, out := runFixture(t, fixtureRouter(t, "", overrides...), "audit", "--json")
	if code != ExitOK {
		t.Fatalf("code=%d out=%q", code, out)
	}
	var result auditResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

var auditChecks = []string{
	"default_password", "anonymous_login", "second_factor", "remote_access", "myfritz", "upnp", "tr069", "ddns", "webdav",
	"port_forwards", "wifi_encryption", "wps", "guest_isolation", "firmware_update", "auto_update",
}

func TestAuditWithoutFindingsSaysSo(t *testing.T) {
	server := fixtureRouter(t, "", secureRouter(t))
	passed := strings.Join(auditChecks, ",")
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"audit"}, "checks: 15\nfindings: 0\npassed[15]: " + passed + "\n"},
		{[]string{"audit", "--json"}, `{"checks":15,"findings_count":0,"findings":[],"unknown":[],"passed":["` + strings.Join(auditChecks, `","`) + `"]}` + "\n"},
	} {
		if code, out := runFixture(t, server, test.args...); code != ExitOK || out != test.want {
			t.Errorf("args=%q code=%d out=%q", test.args, code, out)
		}
	}
}

func TestAuditReportsEachCheck(t *testing.T) {
	const wifiNext = "router-axi wifi --fields service_id,enabled,security_mode"
	beacon := func(mode string) map[string]string {
		return map[string]string{"/wifi1#GetBeaconType": fixture(t, "wifi-security.xml", "11iandWPA3", mode)}
	}
	autoUpdate := func(mode string) map[string]string {
		return map[string]string{"/user-interface#X_AVM-DE_GetInfo": fixture(t, "firmware-ext-info.xml", ">important<", ">"+mode+"<")}
	}
	one := func(key, name, old, replacement string) map[string]string {
		return map[string]string{key: fixture(t, name, old, replacement)}
	}
	for _, test := range []struct {
		insecure map[string]string
		want     auditFinding
	}{
		{one("/security#GetInfo", "account-security-info.xml", "IsDefaultPasswordActive>0<", "IsDefaultPasswordActive>1<"), auditFinding{"default_password", "high", "active", "router-axi account"}},
		{one("/security#X_AVM-DE_GetAnonymousLogin", "account-anonymous-login.xml", "AnonymousLoginEnabled>0<", "AnonymousLoginEnabled>1<"), auditFinding{"anonymous_login", "high", "enabled", "router-axi account"}},
		{one("/auth#GetInfo", "account-auth-info.xml", "<NewEnabled>1<", "<NewEnabled>0<"), auditFinding{"second_factor", "medium", "off", "router-axi account"}},
		{map[string]string{"/remote#GetInfo": committed(t, "exposure-remote-access.xml")}, auditFinding{"remote_access", "high", "enabled", "router-axi exposure"}},
		{map[string]string{"/myfritz#GetInfo": committed(t, "exposure-myfritz.xml")}, auditFinding{"myfritz", "medium", "enabled", "router-axi exposure"}},
		{map[string]string{"/upnp#GetInfo": committed(t, "exposure-upnp.xml")}, auditFinding{"upnp", "medium", "enabled", "router-axi exposure"}},
		{map[string]string{"/mgmsrv#GetInfo": committed(t, "exposure-management-server.xml")}, auditFinding{"tr069", "low", "periodic_inform", "router-axi exposure"}},
		{one("/mgmsrv#GetInfo", "exposure-management-server.xml", "<NewUpgradesManaged>0<", "<NewUpgradesManaged>1<"), auditFinding{"tr069", "low", "upgrades_managed", "router-axi exposure"}},
		{map[string]string{"/remote#GetDDNSInfo": committed(t, "exposure-ddns.xml")}, auditFinding{"ddns", "low", "enabled", "router-axi exposure"}},
		{map[string]string{"/webdav#GetInfo": committed(t, "exposure-webdav.xml")}, auditFinding{"webdav", "low", "enabled", "router-axi exposure"}},
		{map[string]string{"/wanip#GetGenericPortMappingEntry": committed(t, "port-mapping-entry.xml")}, auditFinding{"port_forwards", "medium", "1 enabled", "router-axi forwards"}},
		{beacon("None"), auditFinding{"wifi_encryption", "high", "open", wifiNext}},
		{beacon("OWETrans"), auditFinding{"wifi_encryption", "high", "open_owe_transition", wifiNext}},
		{beacon("Basic"), auditFinding{"wifi_encryption", "high", "wep", wifiNext}},
		{beacon("WPA"), auditFinding{"wifi_encryption", "high", "wpa1", wifiNext}},
		{beacon("WPAand11i"), auditFinding{"wifi_encryption", "high", "wpa1_wpa2_mixed", wifiNext}},
		{map[string]string{"/wifi2#X_AVM-DE_GetWPSInfo": committed(t, "wifi-wps.xml")}, auditFinding{"wps", "medium", "enabled", "router-axi wifi detail --instance 2"}},
		{one("/wifi2#X_AVM-DE_GetWLANExtInfo", "wifi-guest-config.xml", "UserIsolation>1<", "UserIsolation>0<"), auditFinding{"guest_isolation", "medium", "off", "router-axi guest"}},
		{map[string]string{"/user-interface#GetInfo": committed(t, "firmware-info.xml")}, auditFinding{"firmware_update", "high", "available", "router-axi firmware"}},
		{autoUpdate("off"), auditFinding{"auto_update", "medium", "off", "router-axi firmware"}},
		{autoUpdate("notify"), auditFinding{"auto_update", "medium", "notify", "router-axi firmware"}},
	} {
		t.Run(test.want.Check+"_"+test.want.State, func(t *testing.T) {
			result := runAuditJSON(t, secureRouter(t), test.insecure)
			if !slices.Equal(result.Findings, []auditFinding{test.want}) || result.FindingsCount != 1 || len(result.Unknown) != 0 || len(result.Passed) != 14 || slices.Contains(result.Passed, test.want.Check) {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func TestAuditNeverPassesAnUnreadSetting(t *testing.T) {
	overrides := secureRouter(t)
	maps.Copy(overrides, map[string]string{
		"/auth.xml":                        `<scpd><actionList></actionList></scpd>`,
		"/upnp#GetInfo":                    "fault:606",
		"/wifi2#X_AVM-DE_GetWPSInfo":       "fault:606",
		"/wifi2#X_AVM-DE_GetWLANExtInfo":   fixture(t, "wifi-guest-config.xml", "<NewX_AVM-DE_UserIsolation>1</NewX_AVM-DE_UserIsolation>", ""),
		"/user-interface#X_AVM-DE_GetInfo": fixture(t, "firmware-ext-info.xml", ">important<", ">someday<"),
		"/security#GetInfo":                fixture(t, "account-security-info.xml", "<NewX_AVM-DE_IsDefaultPasswordActive>0</NewX_AVM-DE_IsDefaultPasswordActive>", ""),
	})
	code, out := runFixture(t, fixtureRouter(t, "/wanip#GetPortMappingNumberOfEntries", overrides), "audit", "--host", "router.test")
	const want = `checks: 15
findings: 0
unknown[7]{check,severity,code,next}:
  default_password,high,value_not_reported,router-axi account --host router.test
  second_factor,medium,unsupported_capability,router-axi account --host router.test
  upnp,medium,router_protocol_error,router-axi exposure --host router.test
  port_forwards,medium,router_protocol_error,router-axi forwards --host router.test
  wps,medium,router_protocol_error,router-axi wifi detail --instance 2 --host router.test
  guest_isolation,medium,value_not_reported,router-axi guest --host router.test
  auto_update,medium,unrecognized_value,router-axi firmware --host router.test
passed[8]: anonymous_login,remote_access,myfritz,tr069,ddns,webdav,wifi_encryption,firmware_update
`
	if code != ExitOK || out != want {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

// A radio without the WPS action leaves wps unknown, and a finding on another
// radio outweighs that.
func TestAuditWPSAcrossRadios(t *testing.T) {
	overrides := secureRouter(t)
	overrides["/wifi1.xml"] = committed(t, "wifi-scpd.xml")
	unread := runAuditJSON(t, overrides)
	if want := []auditUnknown{{"wps", "medium", "unsupported_capability", "router-axi wifi detail --instance 1"}}; !slices.Equal(unread.Unknown, want) {
		t.Fatalf("unknown=%+v", unread.Unknown)
	}
	overrides["/wifi2#X_AVM-DE_GetWPSInfo"] = fixture(t, "wifi-wps.xml", ">inactive<", ">active<")
	found := runAuditJSON(t, overrides)
	if want := []auditFinding{{"wps", "medium", "enabled", "router-axi wifi detail --instance 2"}}; !slices.Equal(found.Findings, want) || len(found.Unknown) != 0 {
		t.Fatalf("result=%+v", found)
	}
}

func TestAuditSkipsDisabledRadios(t *testing.T) {
	overrides := secureRouter(t)
	overrides["/wifi2#GetInfo"] = fixture(t, "wifi-info.xml", "<NewEnable>1<", "<NewEnable>0<")
	overrides["/wifi2#GetBeaconType"] = fixture(t, "wifi-security.xml", "11iandWPA3", "None")
	overrides["/wifi2#X_AVM-DE_GetWPSInfo"] = committed(t, "wifi-wps.xml")
	overrides["/wifi2#X_AVM-DE_GetWLANExtInfo"] = fixture(t, "wifi-guest-config.xml", "UserIsolation>1<", "UserIsolation>0<")
	if result := runAuditJSON(t, overrides); result.FindingsCount != 0 || len(result.Passed) != 15 {
		t.Fatalf("result=%+v", result)
	}
}

// The router serves its descriptions without a login and rejects only actions.
func TestAuditStopsReadingAfterAFailureThatWouldRepeat(t *testing.T) {
	router := fixtureRouter(t, "", secureRouter(t))
	reject := func(w http.ResponseWriter) { w.WriteHeader(http.StatusUnauthorized) }
	hangUp := func(http.ResponseWriter) { panic(http.ErrAbortHandler) }
	for _, test := range []struct {
		name     string
		answered int32
		fail     func(http.ResponseWriter)
		exit     int
		want     string
		goesOn   bool
	}{
		{"rejected login", 0, reject, ExitAuth, "error:\n  code: authentication_failed\n", false},
		{"no answer", 0, hangUp, ExitNetwork, "error:\n  code: router_unreachable\n", false},
		{"login rejected after one read", 1, reject, ExitOK, "passed[1]: default_password\n", false},
		// An unreachable router after a successful read may answer the next one.
		{"no answer after one read", 1, hangUp, ExitOK, "passed[1]: default_password\n", true},
		// The first of the exposure reads follows the three account reads.
		{"login rejected during exposure", 3, reject, ExitOK, "passed[3]: default_password,anonymous_login,second_factor\n", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var actions atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && actions.Add(1) > test.answered {
					test.fail(w)
					return
				}
				router.Config.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			code, out := runFixture(t, server, "audit")
			if code != test.exit || !strings.Contains(out, test.want) || actions.Load() <= test.answered || (actions.Load() > test.answered+1) != test.goesOn {
				t.Fatalf("code=%d actions=%d out=%q", code, actions.Load(), out)
			}
		})
	}
}

func TestAuditNamesARunnableCommandWhenWiFiCannotBeRead(t *testing.T) {
	overrides := secureRouter(t)
	overrides["/wifi1#GetInfo"] = "fault:606"
	result := runAuditJSON(t, overrides)
	const next = "router-axi wifi --fields service_id,enabled,security_mode"
	want := []auditUnknown{{"wifi_encryption", "high", "router_protocol_error", next}, {"wps", "medium", "router_protocol_error", next}}
	if !slices.Equal(result.Unknown, want) {
		t.Fatalf("unknown=%+v", result.Unknown)
	}
}

func TestAuditFailsOnlyWhenEveryReadFails(t *testing.T) {
	rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(rejecting.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, test := range []struct {
		server *httptest.Server
		exit   int
		code   string
	}{{rejecting, ExitAuth, "authentication_failed"}, {closed, ExitNetwork, "router_unreachable"}} {
		code, out := runFixture(t, test.server, "audit")
		if code != test.exit || !strings.HasPrefix(out, "error:\n  code: "+test.code+"\n") {
			t.Errorf("code=%d out=%q", code, out)
		}
	}
}
