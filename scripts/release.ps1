$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$oldTarget = @($env:GOOS, $env:GOARCH, $env:CGO_ENABLED, $env:POW_BINARY)
Push-Location -LiteralPath $root
try {
    npm run build
    if ($LASTEXITCODE -ne 0) { throw "Frontend build failed" }
    node .\scripts\licenses.mjs
    if ($LASTEXITCODE -ne 0) { throw "Notice generation failed" }
    $out = Join-Path $root 'release/v1.5'
    $bin = Join-Path $out 'bin'
    New-Item -ItemType Directory -Path $out, $bin -Force | Out-Null
    $env:CGO_ENABLED = '0'
    $env:GOARCH = 'amd64'
    $env:GOOS = 'windows'
    $env:POW_BINARY = Join-Path $bin 'powcaptcha.exe'
    go build -trimpath -o $env:POW_BINARY ./cmd/powcaptcha
    if ($LASTEXITCODE -ne 0) { throw "Windows build failed" }
    go test -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw "Go tests failed" }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "Go vet failed" }
    node .\tests\browser.mjs
    if ($LASTEXITCODE -ne 0) { throw "Browser checks failed" }
    $env:GOOS = 'linux'
    go build -trimpath -o (Join-Path $bin 'powcaptcha') ./cmd/powcaptcha
    if ($LASTEXITCODE -ne 0) { throw "Linux build failed" }

    # Use an explicit allow-list. Do not package the current data directory.
    $shared = @('README.md','CHANGELOG.md','DESIGN.md','THIRD_PARTY_NOTICES.txt','docs/INTEGRATION.md','docs/RECOVERY.md','docs/VERIFICATION.md','examples/site.mjs','examples/PowCaptchaVue.vue','examples/PowCaptchaReact.tsx')
    tar.exe -a -cf (Join-Path $out 'PowCaptcha-windows-amd64.zip') Start-PowCaptcha.cmd web/protocol.ts @shared -C $out bin/powcaptcha.exe
    if ($LASTEXITCODE -ne 0) { throw "Windows archive failed" }
    tar.exe -czf (Join-Path $out 'PowCaptcha-linux-amd64.tar.gz') web/protocol.ts @shared -C $out bin/powcaptcha
    if ($LASTEXITCODE -ne 0) { throw "Linux archive failed" }
    $sources = @('wasm/Cargo.toml','wasm/Cargo.lock','wasm/src','cmd','internal','tests','scripts','go.mod','go.sum','package.json','package-lock.json','.gitignore','.prettierrc.json','Start-PowCaptcha.cmd','web')
    tar.exe -a -cf (Join-Path $out 'PowCaptcha-source.zip') --exclude web/dist @sources @shared
    if ($LASTEXITCODE -ne 0) { throw "Source archive failed" }
    $hashes = foreach ($item in @('PowCaptcha-windows-amd64.zip','PowCaptcha-linux-amd64.tar.gz','PowCaptcha-source.zip')) {
        $path = Join-Path $out $item
        $members = tar.exe -tf $path
        if ($LASTEXITCODE -ne 0 -or $members -match '(^|/)(data/|SETUP\.txt|master\.key|node_modules/|artifacts/)|\.(pcbk|sqlite|key)$') {throw "Unexpected archive content"}
        (Get-FileHash -Algorithm SHA256 -LiteralPath $path).Hash.ToLowerInvariant() + '  ' + $item
    }
    Set-Content -LiteralPath (Join-Path $out 'SHA256SUMS.txt') -Encoding ascii -Value $hashes
    $hashes
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED, $env:POW_BINARY = $oldTarget
    Pop-Location
}
