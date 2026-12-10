# Vision

router-axi exists so that an agent or a technical owner can operate a supported home router from a predictable command line without scraping a browser UI.
It serves local-network operators who need trustworthy inspection and deliberate automation.
It owns exactly one thing: an agent-ergonomic CLI over supported router capabilities.

## Agent-facing interface

Every command is non-interactive and scriptable.
Commands return compact structured text by default and JSON when explicitly requested; stdout carries both structured results and errors, while stderr is reserved for diagnostics (currently watch's `output_failed` fallback after stdout fails).
Lists expose only the fields needed for identification and decision-making by default.
Large bodies are truncated with their omitted size and a clear full-content escape hatch.
Empty results state that zero results were found.
Commands include relevant aggregate state when it removes a follow-up query.
Each successful command suggests the next valid operation when one is useful.
Help is concise, consistent, and available at every command level.
Installed session integrations are explicit opt-in, offline, directory-scoped
context only: they never contact the router, read credentials, or mutate router
state. The explicit setup commands may change only the managed local agent
configuration; ordinary commands never register an integration. An installable
Agent Skill remains an on-demand discovery path without per-session token cost.
Read-only watch streams are finite by default with hard polling bounds, explicit
unknown values, observation timestamps, and JSONL for streaming consumers.
Derived rates describe observed counter increases, not inferred traffic across
resets. Cancellation stops polling; a failed sample terminates with a structured
error rather than silently dropping an observation. Watch JSON is JSONL: successful sample objects remain on stdout and a terminal structured error is the final JSON line.

## Read before change

Read-only inspection is the default surface.
Explicit event-log inspection is bounded and filters only documented groups;
telephony entries require explicit group selection. Its router-provided free text
can include usernames, client addresses, and explicitly requested call data, so
identifiers in it are replaced unless the operator asks for the unchanged lines.
Guest Wi-Fi inspection uses only a documented access-point role, exposes the broadcast
SSID only on request, aggregate radio state, and documented timeout and isolation configuration, and never retrieves keys, BSSIDs, or client details.
A state-changing command shows its intended effect before it executes.
Disruptive changes require an explicit confirmation flag and never rely on a prompt.
Mutations are idempotent where the underlying router capability permits it.
Wi-Fi changes verify the requested state; router reboot is explicitly not idempotent.
Configuration export is a read of the router, not a mutation: it writes only to an
explicitly named destination through an atomic owner-only file, never overwrites
an existing file without an explicit flag, and its export passphrase comes only
from a dedicated environment variable, is never reused from login credentials,
and never appears in output. The one-time download address and export contents
are never printed; the export request and download use HTTPS only, so the
passphrase never travels in plaintext, refuse redirects, and fail closed on
untrusted certificates.
Reboot previews identify the selected endpoint, the interruption of all local services,
and the exact confirmed command. A confirmed reboot sends the documented
DeviceConfig:Reboot action once, reports acknowledgement rather than recovery,
and never retries or polls after initiation. A lost response is an uncertain
outcome, not success or permission to repeat. The operator waits for recovery,
reconnects if necessary, and checks the router manually; no recovery deadline
or rollback is promised.
WAN reconnect follows the same contract: its preview identifies the selected
endpoint, the dropped internet connection and possible new external address,
and the exact confirmed command; a confirmed reconnect sends the documented
ForceTermination action once to the active WAN connection service and is
explicitly not idempotent.
Wake-on-LAN previews one validated operator-supplied MAC and the exact confirmed
command; with `--confirm` it sends Hosts:X_AVM-DE_WakeOnLANByMACAddress once,
without device lookup, retries, or polling, and reports router acceptance rather
than device wake. A lost response is an uncertain outcome.
Firmware update check previews the exact confirmed command; with `--confirm` it
sends UserInterface:X_AVM-DE_CheckUpdate once, without retries or polling, never
starts, prepares, or configures an update, and reports router acceptance rather
than update availability. A lost response is an uncertain outcome.
Commands report a machine-readable result or structured error on stdout and a non-zero exit code on failure. Doctor keeps completed compact checks followed by the error; its JSON partial failure is one `{"doctor":<doctor>,"error":<structured error>}` object.
Exit codes follow 0 success (including confirmed no-ops), 1 internal, and
2 usage, extended by 3 authentication, 4 network, 5 unsupported capability,
and 6 router protocol error; any non-zero exit code always means failure.
Secrets never appear in normal output, error messages, or debug logs.

## Private values and the network

Output ends up in agent transcripts, logs, and issue reports. Values that can
identify the owner or the network print only on explicit request, also for free
text such as the event log. Such values are the router serial number, public and
LAN addresses, MAC addresses, DNS servers, the domain name, phone numbers,
contact names, usernames, device names, port-forward descriptions, and SSIDs.
The explicit request is `--show-private`, or the private column named in
`--fields`.

By default a hidden value reads `<hidden>`, in text and JSON alike, and an empty
or unknown value stays empty or unknown. A list of identities prints a summary
of counts and the command that shows the rows. The event log replaces each
identifier it recognizes with a placeholder, and prints no line when it cannot
read the names it must replace. Recognition in free text has limits: it knows the
names the router reports and common identifier shapes, not every word that
identifies someone.

## Honest capability boundaries

The CLI reports unsupported router models, firmware capabilities, and authentication requirements explicitly.
It does not simulate success when the router rejected or could not confirm an operation.
It preserves protocol details behind a stable command contract without promising that undocumented router endpoints are permanent.
Compatibility is earned through tested behavior, not inferred from model names.

## Focus

router-axi is a local router-operations CLI.
It is not a router web interface, a cloud service, a home-automation platform, or a general network scanner.
It does not collect telemetry or require a hosted account to operate a local router.
It does not add an integration until its operational value and safety boundary are clear.

## Change test

A change aligns when it makes a supported router action more observable, safer, more deterministic, or less costly for an agent to perform.
A change should be resisted when it replaces explicit local control with hidden automation, broadens into unrelated network management, or increases default output without eliminating a decision.
