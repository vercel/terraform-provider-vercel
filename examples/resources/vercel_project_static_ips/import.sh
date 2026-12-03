# Project Static IPs can be imported by specifying the project ID.
terraform import vercel_project_static_ips.example prj_xxxxxxxxxxxxxxxxxxxxxxxxxxxx

# Alternatively, specify the team ID and project ID.
terraform import vercel_project_static_ips.example team_xxxxxxxxxxxxxxxxxxxxxxxxxxxx/prj_xxxxxxxxxxxxxxxxxxxxxxxxxxxx
