// Intent: values that can identify the owner or the network print only on
// explicit request (--show-private, or the private column named in --fields),
// and a summary prints by default (VISION.md, "Private values and the network").
package app

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Azd325/router-axi/internal/tr064"
)

// fixtureRouter serves the committed TR-064 fixtures as one router, so every
// command reads through the real client.
// An override replaces one SCPD page ("/path.xml") or action ("/path#Action").
// "fault:606" answers an action with that SOAP fault.
func fixtureRouter(t *testing.T, failing string, overrides ...map[string]string) *httptest.Server {
	t.Helper()
	file := func(name string) string {
		body, err := os.ReadFile("../tr064/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	var description strings.Builder
	description.WriteString(`<?xml version="1.0"?><root><device><serviceList>`)
	for _, s := range []struct{ kind, id, path string }{
		{"DeviceInfo", "DeviceInfo1", "/device"},
		{"Layer3Forwarding", "Layer3Forwarding1", "/layer3"},
		{"WANIPConnection", "WANIPConnection1", "/wanip"},
		{"WANCommonInterfaceConfig", "WANCommonInterfaceConfig1", "/common"},
		{"X_AVM-DE_OnTel", "X_AVM-DE_OnTel1", "/ontel"},
		{"Hosts", "Hosts1", "/hosts"},
		{"LANHostConfigManagement", "LANHostConfigManagement1", "/dhcp"},
		{"LANConfigSecurity", "LANConfigSecurity1", "/security"},
		{"X_AVM-DE_Auth", "X_AVM-DE_Auth1", "/auth"},
		{"WLANConfiguration", "WLANConfiguration1", "/wifi1"},
		{"WLANConfiguration", "WLANConfiguration2", "/wifi2"},
		{"WANDSLInterfaceConfig", "WANDSLInterfaceConfig1", "/dsl"},
		{"UserInterface", "UserInterface1", "/user-interface"},
		{"X_AVM-DE_RemoteAccess", "X_AVM-DE_RemoteAccess1", "/remote"},
		{"X_AVM-DE_MyFritz", "X_AVM-DE_MyFritz1", "/myfritz"},
		{"X_AVM-DE_Storage", "X_AVM-DE_Storage1", "/storage"},
		{"X_AVM-DE_UPnP", "X_AVM-DE_UPnP1", "/upnp"},
		{"X_AVM-DE_WebDAVClient", "X_AVM-DE_WebDAVClient1", "/webdav"},
		{"X_AVM-DE_Speedtest", "X_AVM-DE_Speedtest1", "/speedtest"},
		{"ManagementServer", "ManagementServer1", "/mgmsrv"},
	} {
		description.WriteString("<service><serviceType>urn:dslforum-org:service:" + s.kind + ":1</serviceType><serviceId>urn:" + s.kind + "-com:serviceId:" + s.id + "</serviceId><controlURL>" + s.path + "</controlURL><SCPDURL>" + s.path + ".xml</SCPDURL></service>")
	}
	description.WriteString(`</serviceList></device></root>`)

	pages := map[string]string{
		"/tr64desc.xml":  description.String(),
		"/device.xml":    file("event-log-scpd.xml"),
		"/layer3.xml":    file("layer3-scpd.xml"),
		"/wanip.xml":     `<scpd><actionList><action><name>GetPortMappingNumberOfEntries</name></action><action><name>GetGenericPortMappingEntry</name></action><action><name>X_GetDNSServers</name></action></actionList></scpd>`,
		"/common.xml":    file("wan-detail-common-scpd.xml"),
		"/hosts.xml":     file("device-detail-scpd.xml"),
		"/dhcp.xml":      file("dhcp-scpd.xml"),
		"/security.xml":  file("account-security-scpd.xml"),
		"/auth.xml":      file("account-auth-scpd.xml"),
		"/wifi1.xml":     file("wifi-scpd.xml"),
		"/wifi2.xml":     file("wifi-scpd.xml"),
		"/calllist.lua":  file("calls.xml"),
		"/event-log.lua": file("event-log-identifiers.xml"),
	}
	pages["/dsl.xml"] = file("dsl-detail-scpd.xml")
	pages["/user-interface.xml"] = file("firmware-scpd.xml")
	pages["/remote.xml"] = file("exposure-remote-scpd.xml")
	for _, path := range []string{"/myfritz", "/storage", "/upnp", "/webdav", "/speedtest", "/mgmsrv"} {
		pages[path+".xml"] = file("exposure-info-scpd.xml")
	}
	actions := map[string]string{
		"/device#GetInfo":                          file("device-info.xml"),
		"/device#X_AVM-DE_GetDeviceLogPath":        file("event-log-path.xml"),
		"/layer3#GetDefaultConnectionService":      `<Envelope><NewDefaultConnectionService>urn:dslforum-org:service:WANIPConnection:1</NewDefaultConnectionService></Envelope>`,
		"/wanip#GetStatusInfo":                     file("wan-status.xml"),
		"/wanip#GetExternalIPAddress":              file("wan-ip.xml"),
		"/wanip#X_GetDNSServers":                   file("wan-dns.xml"),
		"/wanip#GetPortMappingNumberOfEntries":     `<Envelope><NewPortMappingNumberOfEntries>1</NewPortMappingNumberOfEntries></Envelope>`,
		"/wanip#GetGenericPortMappingEntry":        file("port-mapping-entry.xml"),
		"/common#GetCommonLinkProperties":          file("wan-common-link.xml"),
		"/common#GetTotalBytesReceived":            file("traffic.xml"),
		"/common#GetTotalBytesSent":                file("traffic.xml"),
		"/common#GetTotalPacketsReceived":          file("wan-packets.xml"),
		"/common#GetTotalPacketsSent":              file("wan-packets.xml"),
		"/common#X_AVM-DE_GetAddonInfos":           strings.ReplaceAll(file("wan-addon.xml"), "__SERVICE_TYPE__", "urn:dslforum-org:service:WANCommonInterfaceConfig:1"),
		"/common#X_AVM-DE_GetActiveProvider":       file("wan-provider.xml"),
		"/common#X_AVM-DE_GetOnlineMonitor":        file("wan-online-monitor.xml"),
		"/ontel#GetCallList":                       file("call-list-url.xml"),
		"/hosts#GetHostNumberOfEntries":            file("host-count.xml"),
		"/hosts#X_AVM-DE_GetSpecificHostEntryByIP": file("device-detail-entry.xml"),
		"/dhcp#GetInfo":                            file("dhcp-info.xml"),
		"/security#X_AVM-DE_GetCurrentUser":        file("account-current-user.xml"),
		"/security#GetInfo":                        file("account-security-info.xml"),
		"/security#X_AVM-DE_GetAnonymousLogin":     file("account-anonymous-login.xml"),
		"/auth#GetInfo":                            file("account-auth-info.xml"),
		"/wifi1#X_AVM-DE_GetWLANExtInfo":           file("wifi-ext-info.xml"),
		"/wifi2#X_AVM-DE_GetWLANExtInfo":           file("wifi-guest-config.xml"),
	}
	for path, ssid := range map[string]string{"/wifi1": "synthetic-ap", "/wifi2": "synthetic-guest"} {
		actions[path+"#GetInfo"] = strings.ReplaceAll(file("wifi-info.xml"), "synthetic-ap", ssid)
		actions[path+"#GetChannelInfo"] = file("wifi-channel.xml")
		actions[path+"#GetTotalAssociations"] = file("wifi-associations.xml")
		actions[path+"#GetBeaconType"] = file("wifi-security.xml")
	}
	actions["/dsl#X_AVM-DE_GetDSLInfo"] = file("dsl-info.xml")
	actions["/dsl#GetStatisticsTotal"] = file("dsl-statistics.xml")
	actions["/dsl#X_AVM-DE_GetDSLDiagnoseInfo"] = file("dsl-diagnose-info.xml")
	actions["/user-interface#GetInfo"] = file("firmware-info.xml")
	actions["/user-interface#X_AVM-DE_GetInfo"] = file("firmware-ext-info.xml")
	actions["/remote#GetInfo"] = file("exposure-remote-access.xml")
	actions["/remote#GetDDNSInfo"] = file("exposure-ddns.xml")
	actions["/myfritz#GetInfo"] = file("exposure-myfritz.xml")
	actions["/storage#GetInfo"] = file("exposure-storage.xml")
	actions["/upnp#GetInfo"] = file("exposure-upnp.xml")
	actions["/webdav#GetInfo"] = file("exposure-webdav.xml")
	actions["/speedtest#GetInfo"] = file("exposure-speedtest.xml")
	actions["/mgmsrv#GetInfo"] = file("exposure-management-server.xml")
	hosts := []string{file("host-entry-0.xml"), file("host-entry-1.xml")}
	for _, override := range overrides {
		for key, body := range override {
			if strings.Contains(key, "#") {
				actions[key] = body
			} else {
				pages[key] = body
			}
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if page, ok := pages[r.URL.Path]; ok {
				_, _ = io.WriteString(w, page)
				return
			}
			t.Errorf("unexpected fixture read %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, action, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPAction"), `"`), "#")
		key := r.URL.Path + "#" + action
		if key == failing {
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
		if key == "/hosts#GetGenericHostEntry" {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			index := 0
			if strings.Contains(string(body), "<NewIndex>1</NewIndex>") {
				index = 1
			}
			_, _ = io.WriteString(w, hosts[index])
			return
		}
		body, ok := actions[key]
		if !ok {
			t.Errorf("unexpected fixture action %s", key)
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		if code, fault := strings.CutPrefix(body, "fault:"); fault {
			w.WriteHeader(http.StatusInternalServerError)
			body = "<Envelope><Body><Fault><detail><UPnPError><errorCode>" + code + "</errorCode></UPnPError></detail></Fault></Body></Envelope>"
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func runFixture(t *testing.T, server *httptest.Server, args ...string) (int, string) {
	t.Helper()
	application := New(func(Config) (Reader, error) {
		return tr064.New(server.URL, "", "", server.Client())
	}, func(string) string { return "" })
	var stdout, stderr bytes.Buffer
	code := application.Run(t.Context(), args, &stdout, &stderr)
	if stderr.Len() != 0 {
		t.Fatalf("args=%q stderr=%q", args, stderr.String())
	}
	return code, stdout.String()
}

// identifiers are the values in the fixtures that can identify the owner or
// the network.
var identifiers = []string{
	"ABC123", "2001:db8::42", "2001:db8::53", "2001:db8:abcd", "203.0.113", "198.51.100.53",
	"+4930123456", "+4940123456", "030987654", "+49 30 1234567", "77001", "Alice", "Telephone",
	"synthetic-account", "invented.person", "abc123synthetic",
	"sanitized-device", "synthetic-host", "synthetic-web",
	"192.0.2.", "02:00:00:00:00", "AA-BB-CC-00-11-22",
	"synthetic.test", "synthetic-ap", "synthetic-guest",
	"private-host", "private-user", "private-server", "private-update", "private-provider",
}

// Each read command, with the identifiers --show-private must print. Those
// values prove that the fixtures reach the command, so the default run can fail.
var privacyReads = map[string]struct {
	invocations [][]string
	shows       []string
}{
	"doctor":   {invocations: [][]string{{"doctor"}}},
	"status":   {[][]string{{"status"}, {}}, []string{"ABC123"}},
	"overview": {[][]string{{"overview"}}, []string{"ABC123", "2001:db8::42"}},
	"wan":      {[][]string{{"wan"}, {"wan", "detail"}}, []string{"2001:db8::42", "2001:db8::53"}},
	"traffic":  {invocations: [][]string{{"traffic"}}},
	"watch":    {invocations: [][]string{{"watch", "--count", "1"}}},
	"calls":    {[][]string{{"calls"}, {"calls", "--all"}, {"calls", "--fields", "id,direction,date,duration"}}, []string{"+4930123456", "Alice"}},
	"event-log": {[][]string{{"event-log"}, {"event-log", "--group", "sys,net,fon,wlan,usb"}}, []string{
		"203.0.113.42", "2001:db8:abcd", "sanitized-device", "synthetic-account", "invented.person", "abc123synthetic", "synthetic-guest", "AA-BB-CC-00-11-22",
	}},
	"devices":  {[][]string{{"devices"}, {"devices", "--all"}, {"devices", "--fields", "interface_type,active"}, {"devices", "detail", "--ip", "192.0.2.20"}}, []string{"sanitized-device", "192.0.2.10", "02:00:00:00:00:10"}},
	"leases":   {[][]string{{"leases"}, {"leases", "--fields", "address_source,active"}}, []string{"sanitized-device", "192.0.2.10", "02:00:00:00:00:10"}},
	"dhcp":     {[][]string{{"dhcp"}}, []string{"192.0.2.200", "synthetic.test"}},
	"dsl":      {invocations: [][]string{{"dsl"}, {"dsl", "detail"}}},
	"firmware": {invocations: [][]string{{"firmware"}}},
	"account":  {[][]string{{"account"}}, []string{"synthetic-account"}},
	"wifi":     {[][]string{{"wifi"}, {"wifi", "--fields", "service_id,enabled"}, {"wifi", "detail", "--instance", "1"}}, []string{"synthetic-ap", "synthetic-guest"}},
	"guest":    {[][]string{{"guest"}}, []string{"synthetic-guest"}},
	"forwards": {[][]string{{"forwards"}, {"forwards", "--fields", "protocol,external_port"}}, []string{"192.0.2.10", "synthetic-web"}},
	"exposure": {invocations: [][]string{{"exposure"}}},
	"audit":    {invocations: [][]string{{"audit"}}},
}

// Commands that change something or never contact the router.
var privacyOtherCommands = []string{"reboot", "wake", "backup", "skill", "setup", "session", "version"}

func TestNoReadCommandPrintsAnIdentifierUnasked(t *testing.T) {
	for command := range commandFlags {
		if _, read := privacyReads[command]; !read && !slices.Contains(privacyOtherCommands, command) {
			t.Errorf("command %s is not covered: add it to privacyReads with its fixtures", command)
		}
	}
	server := fixtureRouter(t, "")
	for command, read := range privacyReads {
		t.Run(command, func(t *testing.T) {
			var shown strings.Builder
			for _, invocation := range read.invocations {
				for _, args := range [][]string{invocation, append(slices.Clone(invocation), "--json")} {
					code, out := runFixture(t, server, args...)
					if code != ExitOK {
						t.Fatalf("args=%q code=%d out=%q", args, code, out)
					}
					// A hint repeats the operator's own --ip; the router did not report it.
					checked := strings.ReplaceAll(out, "--ip 192.0.2.20", "")
					for _, identifier := range identifiers {
						if strings.Contains(checked, identifier) {
							t.Errorf("args=%q printed %q without a request:\n%s", args, identifier, out)
						}
					}
				}
				if showPrivateCommand(commandOf(invocation)) {
					for _, extra := range [][]string{{"--show-private"}, {"--show-private", "--json"}} {
						args := append(slices.Clone(invocation), extra...)
						code, out := runFixture(t, server, args...)
						if code != ExitOK {
							t.Fatalf("args=%q code=%d out=%q", args, code, out)
						}
						shown.WriteString(out)
					}
				}
			}
			for _, identifier := range read.shows {
				if !strings.Contains(shown.String(), identifier) {
					t.Errorf("--show-private never printed %q:\n%s", identifier, shown.String())
				}
			}
		})
	}
}

func commandOf(args []string) options {
	opts, err := parse(args)
	if err != nil {
		return options{command: "invalid"}
	}
	return opts
}

func TestHiddenListsSummarizeAndNamedColumnsPrint(t *testing.T) {
	server := fixtureRouter(t, "")
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"devices"}, "devices: <hidden>\ntotal: 2\nsummary[2]{active,interface_type,count}:\n  false,\"802.11\",1\n  true,Ethernet,1\nnext: router-axi devices --show-private\n"},
		{[]string{"devices", "--json", "--host", "router.test"}, `{"devices":"<hidden>","total":2,"summary":[{"active":false,"interface_type":"802.11","count":1},{"active":true,"interface_type":"Ethernet","count":1}],"next":"router-axi devices --show-private --host router.test"}` + "\n"},
		{[]string{"calls"}, "calls: <hidden>\ntotal: 2\nsummary[2]{direction,count}:\n  incoming,1\n  missed,1\nnext: router-axi calls --show-private\n"},
		{[]string{"forwards", "--all"}, "forwards: <hidden>\ntotal: 1\nsummary[1]{enabled,protocol,count}:\n  true,TCP,1\nnext: router-axi forwards --all --show-private\n"},
		// Naming one private column prints that column and no other private value.
		{[]string{"devices", "--fields", "name,active"}, "devices[2]{name,active}:\n  sanitized-device,true\n  \"\",false\nnext: router-axi devices detail --ip <ip>\n"},
		{[]string{"devices", "--fields", "name", "--json"}, `{"devices":[{"name":"sanitized-device","ip_address":"<hidden>","mac_address":"<hidden>","interface_type":"Ethernet","active":true},{"ip_address":"<hidden>","mac_address":"<hidden>","interface_type":"802.11","active":false}],"total":2,"omitted":0}` + "\n"},
		{[]string{"dhcp", "--json"}, `{"server_configurable":true,"server_enabled":true,"relay_enabled":false,"address_range_start":"<hidden>","address_range_end":"<hidden>","subnet_mask":"255.255.255.0","routers":["<hidden>"],"dns_servers":["<hidden>","<hidden>"],"domain_name":"<hidden>"}` + "\n"},
		{[]string{"account"}, "account:\n  username: \"<hidden>\"\n  anonymous_login_enabled: false\n  default_password_active: false\n  second_factor_enabled: true\n  rights[5]{path,access}:\n    BoxAdmin,none\n    Phone,readwrite\n    Dial,none\n    NAS,readonly\n    HomeAuto,readwrite\nnext: router-axi account --show-private\n"},
	} {
		code, out := runFixture(t, server, test.args...)
		if code != ExitOK || out != test.want {
			t.Errorf("args=%q code=%d out=%q", test.args, code, out)
		}
	}
}

func TestEventLogReplacesIdentifiersWithPlaceholders(t *testing.T) {
	code, out := runFixture(t, fixtureRouter(t, ""), "event-log", "--group", "sys,net,fon,wlan,usb")
	want := `event_log:
  groups: sys,net,fon,wlan,usb
  total: 8
  omitted: 0
lines[8]{group,date,time,text}:
  net,"01.01.26","10:00:00","Internetverbindung wurde erfolgreich hergestellt. IP-Adresse: <ip>, DNS-Server: <ip> und <ip>, Gateway: <ip>"
  net,"01.01.26","09:59:00","IPv6-Präfix wurde erfolgreich bezogen. Neues Präfix: <ip>/56."
  wlan,"01.01.26","09:58:00","WLAN-Gerät hat sich neu angemeldet (5 GHz), 866 Mbit/s, <device>, IP <ip>, MAC <mac>."
  sys,"01.01.26","09:57:00","Anmeldung des Benutzers <user> an der FRITZ!Box-Benutzeroberfläche von IP-Adresse <ip>."
  sys,"01.01.26","09:56:00","Anmeldung des Benutzers <email> ist gescheitert. Adresse https://<hostname> von <device>."
  wlan,"01.01.26","09:55:00","Funknetz <wifi-name> wurde aktiviert, Gerät <mac>."
  fon,"01.01.26","09:54:00","Anmeldung der Internetrufnummer <phone> war erfolgreich. Anruf in Abwesenheit von <phone> an <phone>."
  net,"01.01.26","09:53:00","DSL-Synchronisierung besteht mit 109342/42452 kbit/s."
next: "router-axi event-log --group sys,net,fon,wlan,usb --show-private"
`
	if code != ExitOK || out != want {
		t.Errorf("code=%d out:\n%s", code, out)
	}
}

func TestEventLogPrintsNoLineWhenNamesCannotBeRead(t *testing.T) {
	for _, failing := range []string{"/hosts#GetGenericHostEntry", "/security#X_AVM-DE_GetCurrentUser", "/wifi1#GetInfo"} {
		code, out := runFixture(t, fixtureRouter(t, failing), "event-log", "--json")
		if code != ExitRouter || strings.Contains(out, "Internetverbindung") || !strings.Contains(out, `"hint":"router-axi event-log --show-private"`) {
			t.Errorf("failing=%s code=%d out=%q", failing, code, out)
		}
		code, out = runFixture(t, fixtureRouter(t, failing), "event-log", "--show-private")
		if code != ExitOK || !strings.Contains(out, "Internetverbindung") {
			t.Errorf("failing=%s --show-private code=%d out=%q", failing, code, out)
		}
	}
}
