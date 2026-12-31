# End-to-End Scenarios

These scenarios validate Anchor from the user's point of view before a release: a real browser, a real Mosquitto broker, the real CoAP frontend and simulated devices. They complement the unit tests and replace none of them.

## Run

```sh
make e2e                          # everything
make e2e E2E_ARGS='-g COAP-1'     # one scenario
make e2e-explore                  # a private Anchor with sample devices, to try by hand
```

In Claude Code, `/validate-release` runs the scenarios, looks at what they do not cover, and writes a GO or NO-GO report.

Requirements: Go, Node.js, Google Chrome, Mosquitto with its command-line clients, Grype, and the [mosquitto-go-auth](https://github.com/iegomez/mosquitto-go-auth) plugin. The plugin is expected in `../mosquitto-go-auth/go-auth.so`. A missing tool stops the run: a scenario is never skipped silently.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ANCHOR_E2E_GO_AUTH` | `../mosquitto-go-auth/go-auth.so` | Path of the plugin |
| `ANCHOR_E2E_UPGRADE_FROM` | latest tag before `HEAD` | Release used by the upgrade scenario |
| `ANCHOR_E2E_WORKERS` | `4` | Scenario files run at the same time |
| `ANCHOR_E2E_BROWSER_CHANNEL` | `chrome` | Browser used by Playwright |

Each worker starts its own Anchor on free ports with a new database, so a run never touches `anchor.db` or a running Anchor. Everything is written to `build/e2e`:

- `report/`: HTML report, opened with `npm --prefix e2e run report`
- `results.json`: results for tools
- `results/`: screenshot, trace and logs of each failure
- `runs/`: databases and logs of the last run
- `screens/`: every page on a computer, on a phone and in the dark theme

## Rules

- A scenario checks what a user or a device sees, never the database.
- An assertion targets one precise element. Looking for a word anywhere in a page has already given a false success.
- There are no retries: an intermittent failure is a failure.
- Every scenario also fails on a script error, a 5xx answer, or an error in the logs of Anchor or the CoAP frontend.
- A new user-facing feature comes with its scenario, listed below.
- A new scenario must be seen failing once, for example by breaking the product on purpose.

## Catalogue

| ID | What must work |
| --- | --- |
| START-1 | A new administrator signs in, only with the right password, and signs out |
| START-2 | Without a configured password, the one in the log works and can be changed |
| INT-1 | The MQTT integration shows the real broker state: failed, connected, lost, back |
| INT-2 | The CoAP integration shows the real frontend state: wrong token, healthy, stopped |
| MQTT-1 | Telemetry from a new device appears on its open page |
| MQTT-2 | A device cannot sign in with a wrong password, write for another device, or read its tasks |
| MQTT-3 | A gateway sends data for another device |
| MQTT-4 | A task waits for an offline device, then reports progress and a final status |
| MQTT-5 | A canceled task is not delivered |
| COAP-1 | A device connects with its key, sends data, and keeps its session on a new address (CID) |
| COAP-2 | Read, write and firmware tasks run over CoAP |
| COAP-3 | A task waits for an offline CoAP device |
| COAP-4 | Disabling a credential cuts off a connected device; enabling it lets the device back |
| API-1 | An application backend creates a device, sends data, and runs a signed firmware update |
| API-2 | A rotated or disabled token stops working at once |
| TASK-1 | Read, write and firmware tasks run on a simulated device, which then reports its new version |
| CAMP-1 | A firmware campaign updates a fleet and reports each failure |
| CAMP-2 | A campaign targets a tag; canceling it stops what has not run |
| LIVE-1 | An open page shows the last status when updates follow each other closely |
| LIVE-2 | A page catches up with a change made while it was loading |
| LIVE-3 | An open page shows the last value when messages follow each other closely |
| LIVE-4 | An update leaves open the menu and the tab that the operator is using |
| INV-1 | An operator filters, tags and deletes devices; task history is never erased |
| INV-2 | A device ID already in use is refused |
| REL-1 | A device is only offered the firmware of its model |
| REL-2 | A device model is only offered its own releases as expected release |
| REL-3 | The Updates counter follows the versions that devices report |
| CVE-1 | Anchor finds the CVEs of a release and of its devices, and one can be waived |
| ORG-1 | An invited member works in the organisation without administrator rights, until removed |
| ORG-2 | An organisation cannot see or change another one |
| UPG-1 | A database from the previous release keeps its data, credentials and waiting tasks |
| PAGE-1 | Every page fits a computer and a phone screen |

## Not covered

Say so in every release report:

- real devices and real networks;
- PostgreSQL;
- the macOS, Windows and arm64 builds;
- fleets of more than a few devices;
- browsers other than Chrome;
- TLS and reverse proxies.
