# A Perimeter can be imported by its ID or name.
terraform import vercel_perimeter.example pmtr_xxxxxxxxxxxxxxxxxxxxxxxxxxxx
terraform import vercel_perimeter.example payments-prod

# Alternatively, prefix the ID or name with the team ID.
terraform import vercel_perimeter.example team_xxxxxxxxxxxxxxxxxxxxxxxx/pmtr_xxxxxxxxxxxxxxxxxxxxxxxxxxxx
