$url = "http://localhost:6070/search?q=hello+world&num=5"
try {
    $r = Invoke-WebRequest -Uri $url -TimeoutSec 30 -UseBasicParsing
    Write-Host ("Status: " + $r.StatusCode)
    $content = $r.Content
    $resultCount = ([regex]::Matches($content, 'result')).Count
    Write-Host ("结果元素数: " + $resultCount)
    if ($content -match '<title>([^<]+)</title>') {
        Write-Host ("Title: " + $matches[1])
    }
} catch {
    Write-Host ("Error: " + $_.Exception.Message)
}
