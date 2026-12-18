# Smoke test of scripts/install-cli.ps1 (the client CLI's installer for Windows), run the documented
# way (the script's text piped into Invoke-Expression) in a child PowerShell of the same edition as
# this one, against release assets built from this tree (scripts/cli-dist.sh; -Dist names the
# directory, dist/cli by default) as release v<VERSION> and a host binary built here (Go) as the
# next patch release, behind a fake release list (SKILLS_REGISTRY_CLI_BASE_URL: <root>\v<x.y.z> and
# <root>\releases.json). Checks: the newest release of VERSION's major is picked (drafts,
# prereleases, other majors, suffixed tags and releases without the asset skipped); an install into
# SKILLS_REGISTRY_INSTALL_DIR and into the default directory (a temporary LOCALAPPDATA) reports the
# version; a rerun is "up to date", then "updated" once a newer release is listed, and
# SKILLS_REGISTRY_VERSION installs an exact one; the same over HTTP when python is there; the user
# PATH gets the directory once and is put back afterwards; a corrupted SHA256SUMS, a corrupted
# binary, a missing entry or asset and an unreadable or empty release list are refused with nothing
# installed and an earlier install left as it was; SKILLS_REGISTRY_VERIFY_ATTESTATION calls gh (a
# fake one) and a refusal from it installs nothing; a bad SKILLS_REGISTRY_VERSION and an unsupported
# architecture are refused; no temporary file is left behind. Windows only.
#   pwsh -NoProfile -File scripts/install-cli-smoke.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/install-cli-smoke.ps1 -Dist dist/cli
param([string]$Dist = 'dist/cli')
Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)

function Fail([string]$text) { throw "FAIL: $text" }

$version = (Get-Content -Raw -LiteralPath VERSION).Trim()
$dist = (Resolve-Path -LiteralPath $Dist).Path
$installer = (Resolve-Path -LiteralPath scripts/install-cli.ps1).Path
$shell = (Get-Process -Id $PID).Path
Write-Host "==> PowerShell $($PSVersionTable.PSVersion) ($($PSVersionTable.PSEdition)): $shell"

$cpu = $env:PROCESSOR_ARCHITEW6432
if ([string]::IsNullOrEmpty($cpu)) { $cpu = $env:PROCESSOR_ARCHITECTURE }
$arch = @{ 'AMD64' = 'amd64'; 'ARM64' = 'arm64' }[$cpu]
if (-not $arch) { Fail "unsupported runner architecture $cpu" }
$asset = "skills-registry-windows-$arch.exe"
if (-not (Test-Path -LiteralPath (Join-Path $dist $asset))) { Fail "$dist has no $asset" }

$work = Join-Path ([System.IO.Path]::GetTempPath()) ("install-cli-smoke-" + [guid]::NewGuid().ToString('N'))
$tmp = Join-Path $work 'tmp'
New-Item -ItemType Directory -Force -Path $tmp | Out-Null

# The release root: v<VERSION> (the dist) and v<next> (a host binary reporting <next>).
$parts = $version.Split('.')
$major = [int]$parts[0]
$next = "$($parts[0]).$($parts[1]).$([int]$parts[2] + 1)"
$root = Join-Path $work 'root'
New-Item -ItemType Directory -Force -Path $root | Out-Null
Copy-Item -LiteralPath $dist -Destination (Join-Path $root "v$version") -Recurse
$nextDir = Join-Path $root "v$next"
New-Item -ItemType Directory -Force -Path $nextDir | Out-Null
Write-Host "==> go build ($asset $next)"
$env:CGO_ENABLED = '0'
& go build -trimpath -ldflags "-s -w -X main.version=$next" -o (Join-Path $nextDir $asset) ./cmd/skills-registry
if ($LASTEXITCODE -ne 0) { Fail 'go build failed' }
$nextHash = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $nextDir $asset)).Hash.ToLowerInvariant()
[System.IO.File]::WriteAllText((Join-Path $nextDir 'SHA256SUMS'), "$nextHash  $asset`n")

function Release([string]$tag, [bool]$draft, [bool]$pre, [string[]]$names) {
  [ordered]@{ url = 'https://example.invalid/r'; author = @{ login = 'bot' }; tag_name = $tag; name = "mcp-registry $tag"
    draft = $draft; prerelease = $pre; assets = @($names | ForEach-Object { @{ name = $_; uploader = @{ login = 'bot' } } })
    body = "notes: `"tag_name`": `"v$major.90.0`"" }
}
# WriteReleases <newest listed patch release>: the fake list in <root>\releases.json.
function WriteReleases([string]$newest) {
  $list = @(
    (Release "v$($major + 1).0.0" $false $false @($asset)),
    (Release "v$major.99.0" $false $true @($asset)),
    (Release "v$major.98.0" $true $false @($asset)),
    (Release "v$major.97.0-rc.1" $false $false @($asset)),
    (Release "v$major.96.0" $false $false @('skills-registry-plan9-mips.exe'))
  )
  if ($newest -ne $version) { $list += ,(Release "v$next" $false $false @($asset, 'SHA256SUMS')) }
  $list += ,(Release "v$version" $false $false @('skills-registry-linux-amd64', $asset, 'SHA256SUMS'))
  $list += ,(Release "v$($major - 1).6.2" $false $false @())
  [System.IO.File]::WriteAllText((Join-Path $root 'releases.json'), (ConvertTo-Json -InputObject $list -Depth 6))
}
WriteReleases $version

# The user PATH as stored, to put back at the end.
$envKey = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
$savedUserPath = $envKey.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
$savedUserPathKind = if ($null -ne $savedUserPath) { $envKey.GetValueKind('Path') } else { $null }
function UserPath {
  [string]$envKey.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
}

$names = 'SKILLS_REGISTRY_CLI_BASE_URL', 'SKILLS_REGISTRY_INSTALL_DIR', 'SKILLS_REGISTRY_VERSION',
  'SKILLS_REGISTRY_VERIFY_ATTESTATION', 'SKILLS_REGISTRY_NO_MODIFY_PATH', 'TEMP', 'TMP', 'LOCALAPPDATA',
  'PROCESSOR_ARCHITECTURE', 'PROCESSOR_ARCHITEW6432', 'Path'

# Install @{ NAME = value; ... }: the installer in a child PowerShell with these environment variables
# (on top of the defaults: the fake release root, a clean TEMP, the user PATH left alone; $null removes
# one). Returns the exit code and the output.
function Install([hashtable]$vars) {
  $all = @{
    SKILLS_REGISTRY_CLI_BASE_URL = $root; SKILLS_REGISTRY_INSTALL_DIR = $null; SKILLS_REGISTRY_VERSION = $null
    SKILLS_REGISTRY_VERIFY_ATTESTATION = $null; SKILLS_REGISTRY_NO_MODIFY_PATH = '1'; TEMP = $tmp; TMP = $tmp
  }
  foreach ($k in $vars.Keys) { $all[$k] = $vars[$k] }
  $saved = @{}
  foreach ($k in $names) { $saved[$k] = [Environment]::GetEnvironmentVariable($k, 'Process') }
  $eap = $ErrorActionPreference
  try {
    foreach ($k in $all.Keys) { [Environment]::SetEnvironmentVariable($k, $all[$k], 'Process') }
    $ErrorActionPreference = 'Continue' # the child's error text arrives on stderr
    $out = & $shell -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "Get-Content -Raw -LiteralPath '$installer' | Invoke-Expression" 2>&1 | Out-String
    $code = $LASTEXITCODE
  } finally {
    $ErrorActionPreference = $eap
    foreach ($k in $names) { [Environment]::SetEnvironmentVariable($k, $saved[$k], 'Process') }
  }
  [pscustomobject]@{ Code = $code; Out = $out }
}

function ExpectInstalled([string]$exe, [string]$want) {
  if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) { Fail "$exe was not installed" }
  $printed = (& $exe --version | Out-String).Trim()
  if ($printed -cne "skills-registry $want") { Fail "$exe --version printed '$printed', want $want" }
}

function Snapshot([string]$dir) {
  if (-not (Test-Path -LiteralPath $dir)) { return '' }
  $items = @(Get-ChildItem -LiteralPath $dir -Force -Recurse | ForEach-Object { $_.FullName } | Sort-Object)
  $exe = Join-Path $dir 'skills-registry.exe'
  if (Test-Path -LiteralPath $exe) { $items += (Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash }
  $items -join "`n"
}

# ExpectRefused <pattern> <dir> @{ vars }: the run fails, says so, and <dir> holds what it held before.
function ExpectRefused([string]$pattern, [string]$dir, [hashtable]$vars) {
  $before = Snapshot $dir
  $r = Install $vars
  if ($r.Code -eq 0) { Write-Host $r.Out; Fail "exit 0, want a failure: $pattern" }
  if ($r.Out -notmatch $pattern) { Write-Host $r.Out; Fail "no message matching '$pattern'" }
  if ((Snapshot $dir) -ne $before) { Fail "$dir changed by a refused run ($pattern)" }
}

try {
  Write-Host "==> install the newest $major.x into SKILLS_REGISTRY_INSTALL_DIR ($asset)"
  $a = Join-Path $work 'a'
  $aExe = Join-Path $a 'skills-registry.exe'
  $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $a }
  Write-Host $r.Out
  if ($r.Code -ne 0) { Fail "the installer failed (exit $($r.Code))" }
  ExpectInstalled $aExe $version
  if ($r.Out -notmatch "installed $([regex]::Escape($aExe))") { Fail 'the installer did not say it installed' }
  if ($r.Out -notmatch "(?m)^skills-registry $([regex]::Escape($version))\s*$") { Fail 'the installer did not print the installed version' }
  if ($r.Out -notmatch 'skills-registry login <your gateway URL>') { Fail 'the installer did not print the next step' }
  if ($r.Out -notmatch 'is not on your PATH') { Fail 'no warning about a directory off the PATH' }

  Write-Host '==> a rerun is up to date; a stale binary is replaced'
  $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $a }
  if ($r.Code -ne 0 -or $r.Out -notmatch "skills-registry $([regex]::Escape($version)) is already installed .*: up to date") { Write-Host $r.Out; Fail 'the rerun did not say up to date' }
  Set-Content -LiteralPath $aExe -Value 'stale'
  $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $a }
  if ($r.Code -ne 0) { Write-Host $r.Out; Fail 'the run over a stale binary failed' }
  ExpectInstalled $aExe $version

  Write-Host '==> a newer release is listed: the rerun updates, SKILLS_REGISTRY_VERSION goes back'
  WriteReleases $next
  $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $a }
  if ($r.Code -ne 0 -or $r.Out -notmatch "updated $([regex]::Escape($version)) -> $([regex]::Escape($next))") { Write-Host $r.Out; Fail 'the update did not say updated' }
  ExpectInstalled $aExe $next
  $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $a; SKILLS_REGISTRY_VERSION = $version }
  if ($r.Code -ne 0 -or $r.Out -notmatch "updated $([regex]::Escape($next)) -> $([regex]::Escape($version))") { Write-Host $r.Out; Fail 'SKILLS_REGISTRY_VERSION did not replace the newer one' }
  ExpectInstalled $aExe $version

  Write-Host '==> the default directory'
  $local = Join-Path $work 'local'
  $r = Install @{ LOCALAPPDATA = $local }
  if ($r.Code -ne 0) { Write-Host $r.Out; Fail 'the install into the default directory failed' }
  ExpectInstalled (Join-Path $local 'Programs\skills-registry\skills-registry.exe') $next

  Write-Host '==> the user PATH gets the directory once'
  $p = Join-Path $work 'p'
  foreach ($run in 1, 2) {
    $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $p; SKILLS_REGISTRY_NO_MODIFY_PATH = $null }
    if ($r.Code -ne 0) { Write-Host $r.Out; Fail "the install with a PATH change failed (run $run)" }
    $count = @((UserPath) -split ';' | Where-Object { $_ -ieq $p }).Count
    if ($count -ne 1) { Fail "after run ${run} the user PATH holds $p $count times: $(UserPath)" }
  }
  if ($envKey.GetValueKind('Path') -ne [Microsoft.Win32.RegistryValueKind]::ExpandString) { Fail 'the user PATH is no longer REG_EXPAND_SZ' }
  ExpectInstalled (Join-Path $p 'skills-registry.exe') $next

  $python = Get-Command python -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($python) {
    Write-Host '==> over HTTP'
    $log = Join-Path $work 'http.log'
    $server = Start-Process -FilePath $python.Path -ArgumentList '-u', '-m', 'http.server', '0', '--bind', '127.0.0.1', '--directory', "`"$root`"" `
      -RedirectStandardOutput $log -RedirectStandardError (Join-Path $work 'http.err') -PassThru -WindowStyle Hidden
    try {
      $port = $null
      for ($i = 0; $i -lt 50 -and -not $port; $i++) {
        Start-Sleep -Milliseconds 200
        $text = Get-Content -Raw -LiteralPath $log -ErrorAction SilentlyContinue
        if ($text -match 'port (\d+)') { $port = $Matches[1] }
      }
      if (-not $port) { Fail 'the HTTP server did not start' }
      $h = Join-Path $work 'http'
      $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $h; SKILLS_REGISTRY_CLI_BASE_URL = "http://127.0.0.1:$port/" }
      if ($r.Code -ne 0) { Write-Host $r.Out; Fail 'the install over HTTP failed' }
      ExpectInstalled (Join-Path $h 'skills-registry.exe') $next
      $hm = Join-Path $work 'http-missing'
      ExpectRefused 'cannot download' $hm @{ SKILLS_REGISTRY_INSTALL_DIR = $hm; SKILLS_REGISTRY_CLI_BASE_URL = "http://127.0.0.1:$port"; SKILLS_REGISTRY_VERSION = "$major.0.42" }
      ExpectRefused 'cannot read the release list' $hm @{ SKILLS_REGISTRY_INSTALL_DIR = $hm; SKILLS_REGISTRY_CLI_BASE_URL = "http://127.0.0.1:$port/nowhere" }
    } finally { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
  } else {
    Write-Host '==> over HTTP: skipped (no python)'
  }

  Write-Host '==> corrupted downloads and release lists are refused, nothing installed'
  function Corrupt([string]$name) {
    $d = Join-Path $work $name
    Copy-Item -LiteralPath $root -Destination $d -Recurse
    $d
  }
  $badSums = Corrupt 'bad-sums'
  [System.IO.File]::WriteAllText((Join-Path $badSums "v$next\SHA256SUMS"), (('0' * 64) + "  $asset`n"))
  $badBinary = Corrupt 'bad-binary'
  [System.IO.File]::AppendAllText((Join-Path $badBinary "v$next\$asset"), 'x')
  $noEntry = Corrupt 'no-entry'
  [System.IO.File]::WriteAllText((Join-Path $noEntry "v$next\SHA256SUMS"), (('0' * 64) + "  NOTICES`n"))
  $noAsset = Corrupt 'no-asset'
  Remove-Item -LiteralPath (Join-Path $noAsset "v$next\$asset")
  $noList = Corrupt 'no-list'
  Remove-Item -LiteralPath (Join-Path $noList 'releases.json')
  $emptyList = Corrupt 'empty-list'
  [System.IO.File]::WriteAllText((Join-Path $emptyList 'releases.json'), '[]')
  $fresh = Join-Path $work 'fresh'
  New-Item -ItemType Directory -Force -Path $fresh | Out-Null
  foreach ($dir in $fresh, $a) { # a fresh directory stays empty, an earlier install ($version) unchanged
    ExpectRefused 'checksum mismatch' $dir @{ SKILLS_REGISTRY_INSTALL_DIR = $dir; SKILLS_REGISTRY_CLI_BASE_URL = $badSums }
    ExpectRefused 'checksum mismatch' $dir @{ SKILLS_REGISTRY_INSTALL_DIR = $dir; SKILLS_REGISTRY_CLI_BASE_URL = $badBinary }
    ExpectRefused "SHA256SUMS has no entry for $([regex]::Escape($asset))" $dir @{ SKILLS_REGISTRY_INSTALL_DIR = $dir; SKILLS_REGISTRY_CLI_BASE_URL = $noEntry }
    ExpectRefused 'cannot download' $dir @{ SKILLS_REGISTRY_INSTALL_DIR = $dir; SKILLS_REGISTRY_CLI_BASE_URL = $noAsset }
    ExpectRefused 'cannot read the release list' $dir @{ SKILLS_REGISTRY_INSTALL_DIR = $dir; SKILLS_REGISTRY_CLI_BASE_URL = $noList }
    ExpectRefused "names no $major\.x release with" $dir @{ SKILLS_REGISTRY_INSTALL_DIR = $dir; SKILLS_REGISTRY_CLI_BASE_URL = $emptyList }
  }
  if (@(Get-ChildItem -LiteralPath $fresh -Force).Count -ne 0) { Fail 'a refused run left files in an empty directory' }
  ExpectInstalled $aExe $version

  Write-Host '==> SKILLS_REGISTRY_VERIFY_ATTESTATION calls gh, and its refusal installs nothing'
  $ghOk = Join-Path $work 'gh-ok'
  $ghNo = Join-Path $work 'gh-no'
  $ghArgs = Join-Path $work 'gh-args'
  New-Item -ItemType Directory -Force -Path $ghOk, $ghNo | Out-Null
  [System.IO.File]::WriteAllText((Join-Path $ghOk 'gh.cmd'), "@echo %*>>`"$ghArgs`"`r`n@exit /b 0`r`n")
  [System.IO.File]::WriteAllText((Join-Path $ghNo 'gh.cmd'), "@echo verification failed 1>&2`r`n@exit /b 1`r`n")
  $attested = Join-Path $work 'attested'
  $r = Install @{ SKILLS_REGISTRY_INSTALL_DIR = $attested; SKILLS_REGISTRY_VERIFY_ATTESTATION = '1'; Path = "$ghOk;$env:Path" }
  if ($r.Code -ne 0) { Write-Host $r.Out; Fail 'the install with a verifying gh failed' }
  ExpectInstalled (Join-Path $attested 'skills-registry.exe') $next
  $called = (Get-Content -Raw -LiteralPath $ghArgs).Trim()
  if ($called -notmatch "^attestation verify .*$([regex]::Escape($asset))`"? -R ai-pipes/mcp-registry --source-ref refs/tags/v$([regex]::Escape($next))$") { Fail "gh was called as: $called" }
  $unattested = Join-Path $work 'unattested'
  ExpectRefused 'gh attestation verify refused' $unattested @{ SKILLS_REGISTRY_INSTALL_DIR = $unattested; SKILLS_REGISTRY_VERIFY_ATTESTATION = '1'; Path = "$ghNo;$env:Path" }

  Write-Host '==> bad settings and unsupported architectures are refused'
  ExpectRefused 'must look like 3\.0\.0' $fresh @{ SKILLS_REGISTRY_INSTALL_DIR = $fresh; SKILLS_REGISTRY_VERSION = 'latest' }
  ExpectRefused 'released from 3\.0\.0 on' $fresh @{ SKILLS_REGISTRY_INSTALL_DIR = $fresh; SKILLS_REGISTRY_VERSION = '2.6.2' }
  ExpectRefused "unsupported architecture: 'x86'" $fresh @{ SKILLS_REGISTRY_INSTALL_DIR = $fresh; PROCESSOR_ARCHITECTURE = 'x86'; PROCESSOR_ARCHITEW6432 = $null }
  if (@(Get-ChildItem -LiteralPath $fresh -Force).Count -ne 0) { Fail 'a refused run left files' }

  if (@(Get-ChildItem -LiteralPath $tmp -Force).Count -ne 0) { Fail "the installer left temporary files: $((Get-ChildItem -LiteralPath $tmp -Force).Name -join ', ')" }
  Write-Host 'install-cli smoke: ok'
} finally {
  if ($null -ne $savedUserPath) {
    $envKey.SetValue('Path', $savedUserPath, $savedUserPathKind)
  } else {
    $envKey.DeleteValue('Path', $false)
  }
  $envKey.Close()
  Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
