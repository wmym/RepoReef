try {
    $r = Invoke-WebRequest -Uri "http://localhost:6070" -TimeoutSec 30 -UseBasicParsing
    Write-Host ("Status: " + $r.StatusCode)
    if ($r.Content -match '<title>([^<]+)</title>') {
        Write-Host ("Title: " + $matches[1])
    }
} catch {
    Write-Host ("Error: " + $_.Exception.Message)
}
