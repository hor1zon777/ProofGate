param([string]$PreviousBinary,[string]$LinuxDistribution)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$oldTarget = @($env:GOOS, $env:GOARCH, $env:CGO_ENABLED, $env:POW_BINARY, $env:CC)
Push-Location -LiteralPath $root
try {
    if ((Get-Content web/version.ts -Raw) -notmatch "VERSION = '(v[0-9]+\.[0-9]+(?:\.[0-9]+)?)'") { throw "Invalid web/version.ts" }
    $version = $Matches[1]
    $revision = git rev-parse HEAD
    if (!$revision -or (git status --porcelain)) { throw "Commit changes before packaging" }
    if (!$PreviousBinary) {
        $previous = git tag --merged HEAD --sort=-version:refname | Where-Object { $_ -match '^v[0-9]+\.[0-9]+(\.[0-9]+)?$' -and $_ -ne $version } | Select-Object -First 1
        $PreviousBinary = Join-Path $root "release/ProofGate-$previous/bin/proofgate.exe"
    }
    if (!(Test-Path -LiteralPath $PreviousBinary)) {throw 'Supply -PreviousBinary with the previous Windows executable'}
    npm run build
    if ($LASTEXITCODE -ne 0) { throw "Frontend build failed" }
    node .\scripts\licenses.mjs
    if ($LASTEXITCODE -ne 0) { throw "Notice generation failed" }
    $out = Join-Path $root "release/ProofGate-$version"
    $bin = Join-Path $out 'bin'
    New-Item -ItemType Directory -Path $out, $bin -Force | Out-Null
    $env:CGO_ENABLED = '0'
    $env:GOARCH = 'amd64'
    $env:GOOS = 'windows'
    $env:POW_BINARY = Join-Path $bin 'proofgate.exe'
    go build -trimpath -o $env:POW_BINARY ./cmd/proofgate
    if ($LASTEXITCODE -ne 0) { throw "Windows build failed" }
    go test -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw "Go tests failed" }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "Go vet failed" }
    $env:CGO_ENABLED = '1'
    $env:CC = 'clang -fuse-ld=lld'
    go test -race -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw "Race checks failed" }
    $env:CGO_ENABLED = '0'
    node .\scripts\benchmark-kdf.mjs
    if ($LASTEXITCODE -ne 0) { throw "KDF checks failed" }
    node .\tests\sms.mjs
    if ($LASTEXITCODE -ne 0) { throw "SMS checks failed" }
    node .\tests\browser.mjs
    if ($LASTEXITCODE -ne 0) { throw "Browser checks failed" }
    $env:GOOS = 'linux'
    go build -trimpath -o (Join-Path $bin 'proofgate') ./cmd/proofgate
    if ($LASTEXITCODE -ne 0) { throw "Linux build failed" }

    # Use an explicit allow-list. Do not package the current data directory.
    $shared = @('README.md','ROADMAP.md','CHANGELOG.md','DESIGN.md','THIRD_PARTY_NOTICES.txt','docs/INTEGRATION.md','docs/RECOVERY.md','docs/VERIFICATION.md','docs/PERFORMANCE.md','examples/site.mjs','examples/sms.mjs','examples/ProofGateVue.vue','examples/ProofGateReact.tsx')
    tar.exe -a -cf (Join-Path $out 'ProofGate-windows-amd64.zip') Start-ProofGate.cmd web/protocol.ts @shared -C $out bin/proofgate.exe
    if ($LASTEXITCODE -ne 0) { throw "Windows archive failed" }
    tar.exe -czf (Join-Path $out 'ProofGate-linux-amd64.tar.gz') web/protocol.ts @shared -C $out bin/proofgate
    if ($LASTEXITCODE -ne 0) { throw "Linux archive failed" }
    $sources = @('Dockerfile','compose.yaml','.dockerignore','wasm/Cargo.toml','wasm/Cargo.lock','wasm/src','cmd','internal','tests','scripts','go.mod','go.sum','package.json','package-lock.json','.gitignore','.gitattributes','.prettierrc.json','Start-ProofGate.cmd','web')
    tar.exe -a -cf (Join-Path $out 'ProofGate-source.zip') --exclude web/dist @sources @shared
    if ($LASTEXITCODE -ne 0) { throw "Source archive failed" }
    $hashes = foreach ($item in @('ProofGate-windows-amd64.zip','ProofGate-linux-amd64.tar.gz','ProofGate-source.zip')) {
        $path = Join-Path $out $item
        $members = tar.exe -tf $path
        if ($LASTEXITCODE -ne 0 -or $members -match '(^|/)(data/|SETUP\.txt|master\.key|node_modules/|artifacts/)|\.(pcbk|sqlite|key)$') {throw "Unexpected archive content"}
        (Get-FileHash -Algorithm SHA256 -LiteralPath $path).Hash.ToLowerInvariant() + '  ' + $item
    }
    Set-Content -LiteralPath (Join-Path $out 'SHA256SUMS.txt') -Encoding ascii -Value $hashes
    $verify = Join-Path $root ("artifacts/release-check-" + [guid]::NewGuid().ToString('N'))
    foreach ($line in Get-Content -LiteralPath (Join-Path $out 'SHA256SUMS.txt')) {
        $hash, $name = $line -split '  '
        $package = Join-Path $out $name
        if ((Get-FileHash -LiteralPath $package -Algorithm SHA256).Hash -ne $hash) {throw "Checksum mismatch $name"}
        $dir = Join-Path $verify $name
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
        tar.exe -xf $package -C $dir
        if ($LASTEXITCODE -ne 0) {throw "Extraction failed $name"}
        if ($name -match 'source') {
            foreach ($f in git ls-files) {
                if ((Get-FileHash -LiteralPath (Join-Path $dir $f)).Hash -ne (Get-FileHash -LiteralPath $f).Hash) {throw "Source mismatch $f"}
            }
            continue
        }
        $file = if ($name -match 'windows') {'bin/proofgate.exe'} else {'bin/proofgate'}
        $program = Join-Path $dir $file
        $meta = go version -m $program
        if (!($meta -match "vcs.revision=$revision") -or !($meta -match 'vcs.modified=false') -or (Get-FileHash $program).Hash -ne (Get-FileHash (Join-Path $out $file)).Hash) {throw "Binary mismatch $file"}
        if ($name -match 'windows') {
            node tests/upgrade.mjs $PreviousBinary $program
            if ($LASTEXITCODE -ne 0) {throw 'Upgrade or restore failed'}
        } elseif ($LinuxDistribution) {
            $linuxPath = wsl.exe -d $LinuxDistribution -- wslpath -a $program
            if ($LASTEXITCODE -ne 0) { throw 'Linux path unavailable' }
            wsl.exe -d $LinuxDistribution -- $linuxPath -help
            if ($LASTEXITCODE -ne 0) { throw 'Linux executable failed' }
            wsl.exe -d $LinuxDistribution -- go test -count=1 ./...
            if ($LASTEXITCODE -ne 0) { throw 'Linux tests failed' }
        } else { Write-Warning 'Linux cross-build only. Use -LinuxDistribution to run WSL tests.' }
    }
    Write-Output "Verified $version $revision"
    $hashes
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED, $env:POW_BINARY, $env:CC = $oldTarget
    Pop-Location
}
