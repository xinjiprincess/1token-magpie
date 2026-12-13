# Desktop harness connections

The Agents page lets a Magpie desktop user choose chat models or routing groups
and connect Xbot, Xfriend, or both. The destination adds a private model
source that uses Magpie's live `/v1` gateway. Upstream provider keys and
subscriptions remain in Magpie. Gateway port changes require reconnecting.

[`internal/gui/harness_link.go`](../../internal/gui/harness_link.go) serves the
catalog, starts a pairing and reports status. The native desktop opens a fixed
`xbots://models/connect-magpie` or `xfriend://models/connect-magpie` link for each
chosen target. The browser UI has no pairing routes. The link contains no URL,
model selection or credential. Existing model transfer and backup flows are
separate.

The destination's trusted backend runs `magpie harness-link --stdio` and uses
newline-delimited JSON. Each request has `{id,method,params}` and the answer
has `{id,result}` or `{id,error:{code,message}}`.

| Method | Contract |
| --- | --- |
| `describe` | `{}` returns `{version:1}`. |
| `claim` | `{target,profile_id}` claims a fresh desktop request for the named app (`xbots` or `xfriend`) and the destination's stable, opaque local account or workspace ID. Returns `{version,operation_id,source_id,base_url,caller_key,models}`. The models have the gateway's `/v1/models` shape and `base_url` ends in `/v1`. |
| `commit` | `{target,profile_id,operation_id}` confirms the destination durably stored the connection. A repeated confirmation of the same operation succeeds while its receipt is kept. |
| `abort` | The same tuple with an optional reason code cancels a failed attempt. Any uncommitted key is revoked and an existing working connection is preserved. |

[`internal/harnesslink`](../../internal/harnesslink) holds the request and
receipt state under the current user's private configuration directory. It
stores key identifiers only. A request is valid for five minutes. The first
claim binds it to the local destination profile. An unchanged connection
reuses its valid key. With a replacement, the provisional credential can
read the scoped catalog. Successful commit enables chat and retires the old
credential in the same key-store write. Disconnect revokes the binding's key
and keeps the selection for a future reconnect. Other targets are independent.

[`internal/gateway/harness.go`](../../internal/gateway/harness.go) checks the
dedicated credential before normal loopback auth. It permits direct local
`GET /v1/models` and `POST /v1/chat/completions` only. The scoped catalog has
`X-Magpie-Harness-Version: 1` after successful auth. Exact model IDs travel
unchanged. Selecting a routing group permits its internal fallback, while
selecting its member models does not grant the group itself. Disabled,
revoked and expired credentials fail closed. New model IDs need a new
selection. The desktop credential is not included in backups or sync.

Verification with a temporary HOME is `go test -race -tags nogui
./internal/access ./internal/gateway ./internal/harnesslink -run TestHarness`.
The desktop selection and status dialog is covered by `node --test
internal/gui/tests/harness-link.test.cjs` in Chromium and WebKit.
