# Smoke test end-to-end que verifica el contrato entre ambos servicios.
#
# Requisito: los servicios deben estar ejecutándose previamente mediante:
#     docker compose up --build
# -----------------------------------------------------------------------------
$ErrorActionPreference = 'Stop'

$goBase   = 'http://localhost:8080'
$nodeBase = 'http://localhost:3000'
$failures = 0

function Write-Step($m) { Write-Host "`n=== $m ===" -ForegroundColor Cyan }
function Write-Pass($m) { Write-Host "  PASS  $m" -ForegroundColor Green }
function Write-Fail($m) { Write-Host "  FAIL  $m" -ForegroundColor Red; $script:failures++ }
function Assert-Equal($a, $b, $l) { if ($a -eq $b) { Write-Pass "$l ($a)" } else { Write-Fail "$l - '$a', esperado '$b'" } }
function Assert-Close($a, $b, $l) { if ([Math]::Abs($a - $b) -lt 1e-6) { Write-Pass "$l ($a)" } else { Write-Fail "$l - $a, esperado ~$b" } }

try {
    Write-Step 'Health checks'
    Assert-Equal (Invoke-WebRequest "$nodeBase/health/live" -UseBasicParsing).StatusCode 200 'node-api liveness'
    Assert-Equal (Invoke-WebRequest "$goBase/health/live"   -UseBasicParsing).StatusCode 200 'go-api liveness'
    Assert-Equal (Invoke-WebRequest "$goBase/health/ready"  -UseBasicParsing).StatusCode 200 'go-api readiness'

    Write-Step 'Token RS256: go-api emite, node-api verifica'
    $login = Invoke-RestMethod "$goBase/api/v1/auth/login" -Method Post -Body '{"username":"demo","password":"demo1234"}' -ContentType 'application/json'
    $token = $login.data.accessToken; if ($token) { Write-Pass 'go-api emitió token' } else { Write-Fail 'no se emitió token' }

    $direct = Invoke-RestMethod "$nodeBase/api/v1/statistics" -Method Post -Headers @{ Authorization = "Bearer $token" } -Body '{"original":[[4,1],[2,3]],"rotated":[[2,4],[3,1]],"q":[[1,0],[0,1]],"r":[[2,0],[0,2]]}' -ContentType 'application/json'
    Assert-Equal $direct.data.sum 26 'node-api verificó token y calculó stats (4 matrices)'

    try { Invoke-WebRequest "$nodeBase/api/v1/statistics" -Method Post -Body '{"original":[[1]],"rotated":[[1]],"q":[[1]],"r":[[1]]}' -ContentType 'application/json' -UseBasicParsing | Out-Null; Write-Fail 'node-api aceptó request sin auth' }
    catch { Assert-Equal $_.Exception.Response.StatusCode.value__ 401 'node-api rechaza sin token' }

    Write-Step 'Pipeline: go-api -> QR -> node-api -> estadísticas'
    $headers = @{ Authorization = "Bearer $token" }
    $result = Invoke-RestMethod "$goBase/api/v1/matrix/process" -Method Post -Headers $headers -Body '{"matrix":[[4,1],[2,3]]}' -ContentType 'application/json'

    Assert-Equal ($result.data.original | ForEach-Object { $_ }).Count 4 'original retornada (4 valores)'
    Assert-Equal ($result.data.rotated | ForEach-Object { $_ }).Count 4 'rotated retornada (4 valores)'
    Assert-Equal ($result.data.qr.q | ForEach-Object { $_ }).Count 4 'Q retornada (4 valores)'
    Assert-Equal ($result.data.qr.r | ForEach-Object { $_ }).Count 4 'R retornada (4 valores)'

    if ($null -ne $result.data.statistics.sum) { Write-Pass 'statistics.sum presente' } else { Write-Fail 'statistics.sum es null' }
    if ($null -ne $result.data.statistics.average) { Write-Pass 'statistics.average presente' } else { Write-Fail 'statistics.average es null' }
    if ($null -ne $result.data.statistics.max) { Write-Pass 'statistics.max presente' } else { Write-Fail 'statistics.max es null' }
    if ($null -ne $result.data.statistics.min) { Write-Pass 'statistics.min presente' } else { Write-Fail 'statistics.min es null' }
    if ($null -ne $result.data.statistics.anyDiagonal) { Write-Pass 'statistics.anyDiagonal presente' } else { Write-Fail 'statistics.anyDiagonal es null' }

    $allValues = @()
    foreach ($row in $result.data.original) { $allValues += $row }
    foreach ($row in $result.data.rotated) { $allValues += $row }
    foreach ($row in $result.data.qr.q) { $allValues += $row }
    foreach ($row in $result.data.qr.r) { $allValues += $row }
    $expectedSum = ($allValues | Measure-Object -Sum).Sum
    Assert-Close $result.data.statistics.sum $expectedSum 'sum coincide con las 4 matrices'
    $expectedMax = ($allValues | Measure-Object -Maximum).Maximum
    Assert-Close $result.data.statistics.max $expectedMax 'max coincide con las 4 matrices'

    Write-Step 'Matriz identidad (tolerancia float)'
    $identity = Invoke-RestMethod "$goBase/api/v1/matrix/process" -Method Post -Headers $headers -Body '{"matrix":[[1,0],[0,1]]}' -ContentType 'application/json'
    if ($identity.data.statistics.anyDiagonal -eq $true) { Write-Pass 'identidad detectada como diagonal (tolerancia 1e-9)' }
    else { Write-Fail 'identidad NO detectada como diagonal' }

    Write-Step 'Request ID se propaga entre servicios'
    $traced = Invoke-WebRequest "$goBase/api/v1/matrix/process" -Method Post -Headers ($headers + @{ 'X-Request-ID' = 'e2e-trace-42' }) -Body '{"matrix":[[2,0],[0,2]]}' -ContentType 'application/json' -UseBasicParsing
    Assert-Equal $traced.Headers['X-Request-ID'] 'e2e-trace-42' 'go-api refleja request id'

    Write-Step 'Validación rechaza entrada incorrecta'
    foreach ($case in @(
        @{ Endpoint = 'matrix/factorize'; Body = '{"matrix":[[1,2,3],[4,5,6]]}'; Expected = 422; Label = 'matriz ancha' },
        @{ Endpoint = 'matrix/process'; Body = '{"matrix":[[1,2],[3]]}'; Expected = 422; Label = 'matriz irregular' },
        @{ Endpoint = 'matrix/process'; Body = '{"matrix":[]}'; Expected = 422; Label = 'matriz vacía' }
    )) {
        try { Invoke-WebRequest "$goBase/api/v1/$($case.Endpoint)" -Method Post -Headers $headers -Body $case.Body -ContentType 'application/json' -UseBasicParsing | Out-Null; Write-Fail "$($case.Label) debería ser rechazada" }
        catch { Assert-Equal $_.Exception.Response.StatusCode.value__ $case.Expected $case.Label }
    }

    Write-Host ''; if ($failures -eq 0) { Write-Host 'SMOKE TEST PASÓ' -ForegroundColor Green } else { Write-Host "SMOKE TEST FALLÓ: $failures aserción(es)" -ForegroundColor Red }
    exit $failures
} finally {
    # No background jobs to clean up — Docker handles the lifecycle.
}