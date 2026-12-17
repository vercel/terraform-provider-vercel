# If importing with a default team configured in the provider, simply use the
# audit_log_drain_id.
terraform import vercel_audit_log_drain.example drn_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx

# Alternatively, import using team_id/audit_log_drain_id.
terraform import vercel_audit_log_drain.example team_xxxxxxxxxxxxxxxxxxxxxxxx/drn_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx

# Note: if the Vercel API hides drain secrets in its responses, imported header
# values, the signing secret and the endpoint's credentials, path and query are
# stored as masked values (for example "<redacted>"), so the next plan replaces
# the drain to apply the values from your configuration.
