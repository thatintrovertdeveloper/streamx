# Test if Trakt is configured in the app
Invoke-RestMethod -Uri 'http://localhost:7000/config' -Method Get | ConvertTo-Json -Depth 3
