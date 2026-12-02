---
page_title: "Adopt existing Vercel projects"
description: |-
  Discover existing Vercel projects, choose what Terraform should manage, and review protection before applying changes.
---

# Adopt existing Vercel projects

Decide whether Terraform should own the whole project or only specific protection settings. Start with one project and review its first plan before adopting the rest.

## Find and select projects

Use the [`vercel_projects` data source](../data-sources/projects) to find projects visible to your credentials. It uses the provider's default team unless you set `team_id`, and queries your personal account if no team is configured. Filter by repository URL, framework, or configured protection. All supplied filters must match. To look up one known project, use the [`vercel_project` data source](../data-sources/project) with its ID or name.

Confirm the owning team and record the stable project IDs you intend to manage. Use a fixed selection of those IDs in configuration. For example, if you discover projects with `passport_enabled = false` and use the results directly as `for_each` keys, enabling Passport can make the projects disappear from the selection and plan to destroy the standalone Passport resources. Protection filters report configured settings; bypasses and exceptions can still allow access.

## Import the whole project when Terraform should own its lifecycle

Use the [`vercel_project` import examples](../resources/project#import) for a single project. Use its project ID and, for a team project, confirm the provider's default team or supply the owning team explicitly. Terraform 1.12 and later support import by identity. For bulk adoption, Terraform 1.14 and later can use the [`vercel_project` list resource](../list-resources/project) to generate resource and import blocks with `terraform query -generate-config-out=generated.tf`.

Review each generated or hand-written resource against the live project before applying. Supply any required inputs that discovery or import could not recover, such as an existing password if you choose to own inline password protection. The API does not return protection passwords. Check the first plan for unintentional changes to existing settings, replacements, or deletes. An import block can import and update a project in the same apply if the configuration differs from the live settings. Destroying an adopted project resource deletes the project; add `lifecycle.prevent_destroy` if Terraform should reject project deletion while the resource remains configured.

## Adopt protection settings on their own

Standalone resources take a project ID and can manage protection without importing the project itself. If `vercel_project` already manages the project, use the relevant ownership flag and omit the corresponding inline attributes as part of the handoff. Give each setting one owner across all Terraform states. Match the live settings you intend to keep and review the plan before applying; an import reads the settings, but the first apply can still change or remove them.

- **[Deployment protection](../resources/project_deployment_protection#adoption-and-removal):** Set `manage_deployment_protection = false` on `vercel_project` and omit inline Vercel Authentication, password protection, and Trusted IPs. For partial adoption, skip import and configure only the methods you want to own. Import adopts every enabled method, so configure each imported method you want to keep, including the existing Trusted IP addresses and scopes. Omitting an imported method disables it on apply. You can keep an existing password by configuring its protection scope without setting the write-only password arguments.
- **[Passport](../resources/project_passport):** Set `manage_passport = false` and omit inline `passport`. To adopt existing Passport settings, import while Passport is enabled and match the live Connect application and deployment scope. The standalone resource requires an eligible Enterprise team and Owner permissions.
- **[Trusted Sources](../resources/project_trusted_sources#adoption-and-removal):** Set `manage_trusted_sources = false` and omit inline `trusted_sources`. Import first, then reconcile the full lists of trusted projects and external sources, including their rules. Applying the standalone resource replaces both lists, so entries missing from configuration are removed. Review the live same-repository Vercel CI setting as well. If the plan shows a change you cannot explain, stop before applying.

To stop managing a standalone resource while leaving its live settings in place, follow its `removed` block example with `destroy = false`. A normal destroy disables the owned protection methods or clears the Trusted Sources lists.

## Check visible access with inventory assertions

Use the [`vercel_project_protection_inventory` postcondition example](../data-sources/project_protection_inventory#optional-plan-assertions) to reject visible entries that you have not approved. Read and review the inventory first, then record approved `approval_key` values in configuration. Keep that list independent of the live result so a new entry cannot approve itself.

Keep project and team inputs known and run a normal plan with refresh enabled. If Terraform defers the inventory read to apply, the postcondition runs then. A passing check only confirms that the entries reported by that read were approved. The public APIs cannot show every access route for every deployment or token, so `complete` is currently always `false`. Use `incomplete_reasons` to understand known gaps. The assertion does not prevent later changes outside Terraform.
