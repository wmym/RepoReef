foreach ($port in @(6090, 6080, 6070)) {
    try {
        $r = Invoke-WebRequest -Uri "http://localhost:$port" -TimeoutSec 15 -UseBasicParsing
        $title = if ($r.Content -match '<title>([^<]+)</title>') { $matches[1] } else { "-" }
        Write-Host "$port => $($r.StatusCode) $title"
    } catch {
        Write-Host "$port => ERROR: $($_.Exception.Message)"
    }
}
try {
    $r = Invoke-WebRequest -Uri "http://localhost:6090/status" -TimeoutSec 15 -UseBasicParsing
    Write-Host "6090/status => $($r.StatusCode)"
} catch { Write-Host "6090/status => ERROR" }
