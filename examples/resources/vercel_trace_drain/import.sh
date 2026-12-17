# If importing into a personal account, or with a default team configured in
# the provider, simply use the trace_drain_id.
terraform import vercel_trace_drain.example drn_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx

# Alternatively, you can import via team_id/trace_drain_id.
terraform import vercel_trace_drain.example team_xxxxxxxxxxxxxxxxxxxxxxxx/drn_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx

# Note: if the Vercel API hides drain secrets in its responses, imported header
# values, the signing secret and the endpoint's credentials, path and query are
# stored as masked values (for example "<redacted>"), so the next plan replaces
# the drain to apply the values from your configuration.
