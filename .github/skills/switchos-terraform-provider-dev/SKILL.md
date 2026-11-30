---
name: switchos-terraform-provider-dev
description: "Use when: working on the SwOS Terraform/OpenTofu provider (becloudless/switchos-terraform-provider): resources switchos_sys, switchos_vlan, switchos_port, switchos_snmp, board capability validation with ModifyPlan, enum attributes, 'Provider produced inconsistent result after apply', acceptance tests against a real switch (TF_ACC), terraform-plugin-framework / terraform-plugin-testing version conflicts."
---

# switchos-terraform-provider

Depends on [switchos-client](https://github.com/becloudless/switchos-client) (skill `switchos-client-dev` in that repo). Never apply against a real switch without the maintainer's approval; never `tofu apply` on behalf of the user.

## Capability validation (no per-board tables)

- Do not hardcode a per-board capability table in the provider and do not add one to the client: a static table proved wrong against live devices (VLAN `igmp_snooping` is declared in a board schema but absent on the real device).
- Design: the client leaves a field `nil` when the device's wire response lacks the key. Each resource's `ModifyPlan` does a live read during plan, and for every attribute explicitly set in CONFIG (`req.Config`, not Plan or State) whose freshly read field is `nil`, adds an attribute-scoped error through the shared `requireSupported()` helper in `client.go` ("Field not supported by this device"). No per-board conditionals anywhere.
- Why it exists: the framework turns "Optional+Computed attribute is known in the plan but null after apply" (a device silently dropping an unsupported field) into the hard error `Provider produced inconsistent result after apply`. Example configs and real applies must omit fields unsupported on that board.
- Known gap: `switchos_vlan` samples support from the target VLAN entry or any other entry; with an empty VLAN table the check is skipped and the failure appears at apply time. Documented in the README section on capability validation.
- css106p reality: `switchos_vlan` can only manage `vlan_id`; `switchos_port.name` is unsupported there; its Sys exposes identity and the allow-from settings only.

## Enums

Enum-typed client fields are exposed as `types.String` validated with `stringvalidator.OneOf`, plus the ModifyPlan check for board-varying ones (`LinkSpeed`). `internal/provider/enums.go` only bridges to the client (`enumToStringValue`, `enumFromStringValue`, board-aware `linkSpeedToStringValue`/`linkSpeedFromStringValue`). Array helpers in `client.go` are generic (`arrayGet[T]`, `arraySet[T]`, `arrayLen[T]`).

## Tests

- Acceptance test `internal/provider/sys_resource_acc_test.go` uses `terraform-plugin-testing`. It reads the device's current state through the client first and asserts the same value, so apply is idempotent on real hardware (SwOS writes are full-page replaces). First statement: `if os.Getenv("TF_ACC") == "" { t.Skip(...) }`, before any device I/O (the framework's own gate runs after the body); skip, do not fail, when the device is unreachable. Run: `TF_ACC=1 go test ./internal/provider/... -run TestAccProvider_RealDevice -v`. The testing library downloads a terraform CLI itself if none is on `PATH`.
- Adding `terraform-plugin-testing@latest` can pull a `terraform-plugin-go` that is incompatible with the pinned `terraform-plugin-framework` (`*Server doesn't implement tfprotov6.ProviderServer`): `go get github.com/hashicorp/terraform-plugin-framework@latest`, then `go mod tidy`.
- Stray objects left on a device by an interrupted apply are reconciled with `tofu import <addr> <id>`, not by deleting device config by hand.
- New Go files: check line 1 for a spurious duplicate `package` line after creation.
