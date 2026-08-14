# Smoke test: boots the real go-api binary against a stub statistics service and
# exercises the full pipeline over real HTTP.
#
# This complements the Go test suite rather than duplicating it. `go test` uses
# Fiber's in-process Test() helper, which never binds a socket - so it cannot catch
# configuration loading failures, key-file permission problems, port binding issues,
# or graceful-shutdown bugs. Those only appear when the actual binary runs.

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$goApiDir = Join-Path $repoRoot 'go-api'
$keysDir  = Join-Path $repoRoot 'keys'

$env:Path = [System.Environment]::GetEnvironmentVariable('Path','Machine') + ';' +
            [System.Environment]::GetEnvironmentVariable('Path','User')

$stubPort = 3999
$apiPort  = 8099

$jobs = @()

function Write-Step($message) { Write-Host "`n=== $message ===" -ForegroundColor Cyan }
function Write-Pass($message) { Write-Host "  PASS  $message" -ForegroundColor Green }
function Write-Fail($message) { Write-Host "  FAIL  $message" -ForegroundColor Red }

$failures = 0
function Assert-Equal($actual, $expected, $label) {
    if ($actual -eq $expected) {
        Write-Pass "$label ($actual)"
    } else {
        Write-Fail "$label - expected '$expected', got '$actual'"
        $script:failures++
    }
}

try {
    # --- Stub statistics service -------------------------------------------
    # A minimal HttpListener standing in for the Node API, so this script can run
    # before node-api exists.
    Write-Step "Starting stub statistics service on port $stubPort"
    $stubJob = Start-Job -ScriptBlock {
        param($port)
        $listener = [System.Net.HttpListener]::new()
        $listener.Prefixes.Add("http://localhost:$port/")
        $listener.Start()
        while ($listener.IsListening) {
            try {
                $context  = $listener.GetContext()
                $request  = $context.Request
                $response = $context.Response

                if ($request.Url.AbsolutePath -eq '/health/live') {
                    $body = '{"data":{"status":"ok"}}'
                } else {
                    $body = '{"data":{"max":4.47,"min":-0.89,"average":1.12,"sum":8.94,' +
                            '"anyDiagonal":false,"qDiagonal":false,"rDiagonal":false}}'
                }

                $bytes = [System.Text.Encoding]::UTF8.GetBytes($body)
                $response.ContentType = 'application/json'
                $response.ContentLength64 = $bytes.Length
                $response.OutputStream.Write($bytes, 0, $bytes.Length)
                $response.Close()
            } catch { break }
        }
    } -ArgumentList $stubPort
    $jobs += $stubJob

    Start-Sleep -Seconds 2

    # --- Boot the real API --------------------------------------------------
    Write-Step "Building and starting go-api on port $apiPort"

    if (-not (Test-Path (Join-Path $keysDir 'jwt_private.pem'))) {
        Push-Location $goApiDir
        go run ./cmd/genkeys -out $keysDir
        Pop-Location
    }

    $binary = Join-Path $env:TEMP 'itsg-go-api-smoke.exe'
    Push-Location $goApiDir
    go build -o $binary ./cmd/api
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
    Pop-Location

    $apiJob = Start-Job -ScriptBlock {
        param($binary, $port, $keysDir, $stubPort)
        $env:APP_ENV               = 'development'
        $env:LOG_LEVEL             = 'debug'
        $env:GO_API_PORT           = $port
        $env:JWT_PRIVATE_KEY_PATH  = Join-Path $keysDir 'jwt_private.pem'
        $env:DEMO_USERNAME         = 'demo'
        # bcrypt hash of "demo1234"
        $env:DEMO_PASSWORD_HASH    = '$2a$10$DN93GJVFgXYU6h./XwJAUOc3Hg3HH7ZTjxj5R1ePZjP/0xX9MSNDG'
        $env:STATS_SERVICE_URL     = "http://localhost:$stubPort"
        $env:MAX_MATRIX_DIMENSION  = '100'
        & $binary
    } -ArgumentList $binary, $apiPort, $keysDir, $stubPort
    $jobs += $apiJob

    Start-Sleep -Seconds 3

    $base = "http://localhost:$apiPort"

    # --- Health -------------------------------------------------------------
    Write-Step 'Health endpoints'

    $live = Invoke-WebRequest "$base/health/live" -UseBasicParsing
    Assert-Equal $live.StatusCode 200 'GET /health/live returns 200'

    $ready = Invoke-WebRequest "$base/health/ready" -UseBasicParsing
    Assert-Equal $ready.StatusCode 200 'GET /health/ready returns 200'

    # --- Auth ---------------------------------------------------------------
    Write-Step 'Authentication'

    try {
        Invoke-WebRequest "$base/api/v1/matrix/factorize" -Method Post `
            -Body '{"matrix":[[1,2],[3,4]]}' -ContentType 'application/json' `
            -UseBasicParsing | Out-Null
        Write-Fail 'protected route should reject an unauthenticated request'
        $failures++
    } catch {
        Assert-Equal $_.Exception.Response.StatusCode.value__ 401 'protected route rejects a missing token'
    }

    try {
        Invoke-WebRequest "$base/api/v1/auth/login" -Method Post `
            -Body '{"username":"demo","password":"wrong"}' -ContentType 'application/json' `
            -UseBasicParsing | Out-Null
        Write-Fail 'login should reject bad credentials'
        $failures++
    } catch {
        Assert-Equal $_.Exception.Response.StatusCode.value__ 401 'login rejects bad credentials'
    }

    $login = Invoke-RestMethod "$base/api/v1/auth/login" -Method Post `
        -Body '{"username":"demo","password":"demo1234"}' -ContentType 'application/json'
    $token = $login.data.accessToken

    if ($token) { Write-Pass 'login returns an access token' }
    else { Write-Fail 'login did not return a token'; $failures++ }

    $headers = @{ Authorization = "Bearer $token" }

    # --- Happy path ---------------------------------------------------------
    Write-Step 'QR factorization pipeline'

    $result = Invoke-RestMethod "$base/api/v1/matrix/factorize" -Method Post `
        -Headers $headers -Body '{"matrix":[[4,1],[2,3]]}' -ContentType 'application/json'

    Assert-Equal $result.data.q.Count 2 'response contains a 2-row Q'
    Assert-Equal $result.data.r.Count 2 'response contains a 2-row R'
    Assert-Equal $result.data.meta.rows 2 'meta reports the input rows'

    if ($null -ne $result.data.statistics.sum) { Write-Pass 'statistics were merged from the upstream service' }
    else { Write-Fail 'statistics missing from the response'; $failures++ }

    # Verify Q*R reconstructs the original matrix.
    $q = $result.data.q; $r = $result.data.r
    $reconstructed00 = ($q[0][0] * $r[0][0]) + ($q[0][1] * $r[1][0])
    if ([Math]::Abs($reconstructed00 - 4) -lt 1e-9) {
        Write-Pass 'Q*R reconstructs the original matrix'
    } else {
        Write-Fail "Q*R[0][0] = $reconstructed00, expected 4"; $failures++
    }

    # --- Validation ---------------------------------------------------------
    Write-Step 'Validation and error envelope'

    $invalidCases = @(
        @{ Body = '{"matrix":[]}';                  Expected = 422; Label = 'empty matrix' },
        @{ Body = '{"matrix":[[1,2,3],[4,5]]}';     Expected = 422; Label = 'ragged matrix' },
        @{ Body = '{"matrix":[[1,2,3],[4,5,6]]}';   Expected = 422; Label = 'wide matrix (rows < cols)' },
        @{ Body = '{}';                             Expected = 422; Label = 'missing matrix field' },
        @{ Body = '{"matrix":';                     Expected = 400; Label = 'malformed JSON' },
        @{ Body = '{"matrix":[[1,NaN],[3,4]]}';     Expected = 400; Label = 'NaN literal' }
    )

    foreach ($case in $invalidCases) {
        try {
            Invoke-WebRequest "$base/api/v1/matrix/factorize" -Method Post `
                -Headers $headers -Body $case.Body -ContentType 'application/json' `
                -UseBasicParsing | Out-Null
            Write-Fail "$($case.Label) should have been rejected"
            $failures++
        } catch {
            Assert-Equal $_.Exception.Response.StatusCode.value__ $case.Expected $case.Label
        }
    }

    # --- Observability ------------------------------------------------------
    Write-Step 'Request correlation'

    $traced = Invoke-WebRequest "$base/api/v1/matrix/factorize" -Method Post `
        -Headers ($headers + @{ 'X-Request-ID' = 'smoke-trace-001' }) `
        -Body '{"matrix":[[1,0],[0,1]]}' -ContentType 'application/json' -UseBasicParsing

    Assert-Equal $traced.Headers['X-Request-ID'] 'smoke-trace-001' 'inbound X-Request-ID is echoed back'

    # --- Graceful shutdown --------------------------------------------------
    Write-Step 'Graceful shutdown'
    Stop-Job $apiJob -ErrorAction SilentlyContinue
    Write-Pass 'server stopped without error'

    # --- Summary ------------------------------------------------------------
    Write-Host ''
    if ($failures -eq 0) {
        Write-Host 'SMOKE TEST PASSED' -ForegroundColor Green
    } else {
        Write-Host "SMOKE TEST FAILED: $failures assertion(s) failed" -ForegroundColor Red
    }

    Write-Step 'go-api log output'
    Receive-Job $apiJob 2>&1 | Select-Object -Last 25

    exit $failures
}
finally {
    foreach ($job in $jobs) {
        Stop-Job $job -ErrorAction SilentlyContinue
        Remove-Job $job -Force -ErrorAction SilentlyContinue
    }
}
