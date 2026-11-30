# If importing into a personal account, or with a team configured on
# the provider, simply use the global config id and token value.
# - edge_config_id can be found by navigating to the Global Config in the Vercel UI. It should begin with `ecfg_`.
# - token can be found in the Vercel UI under Storage, Global Config, the specific Global Config, Tokens.
terraform import vercel_global_config_token.example ecfg_xxxxxxxxxxxxxxxxxxxxxxxxxxxx/xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx

# Alternatively, you can import via the team_id and edge_config_id.
# - team_id can be found in the team `settings` tab in the Vercel UI.
# - edge_config_id can be found by navigating to the Global Config in the Vercel UI. It should begin with `ecfg_`.
# - token can be found in the Vercel UI under Storage, Global Config, the specific Global Config, Tokens.
terraform import vercel_global_config_token.example team_xxxxxxxxxxxxxxxxxxxxxxxx/ecfg_xxxxxxxxxxxxxxxxxxxxxxxxxxxx/xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx
