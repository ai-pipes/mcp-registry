# mcp-registry: install or update the client CLI skills-registry on Windows (PowerShell 5.1 or 7).
#
#   irm https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.ps1 | iex
#
# What it does, in order: detects the architecture (AMD64, ARM64); finds the newest 3.x release
# that has a binary for it (GitHub's release list; no drafts, no prereleases, never another major),
# or takes the one SKILLS_REGISTRY_VERSION names; stops there when that version is installed
# already; downloads skills-registry-windows-<arch>.exe and SHA256SUMS of that release from its
# GitHub Release page; checks the binary's SHA-256 (Get-FileHash) against SHA256SUMS and refuses a
# mismatch; with SKILLS_REGISTRY_VERIFY_ATTESTATION=1 also checks its build provenance with
# `gh attestation verify`; runs it once (`--version` must print the release); then puts it in place
# as <dir>\skills-registry.exe in one replace, so a failed run leaves an earlier install as it was;
# adds <dir> to the user's PATH (HKCU\Environment, never the machine's) when missing, and to this
# session's. It needs no administrator rights.
#
# Running it again updates to the newest 3.x release (`skills-registry self-update` does the same).
# Linux and macOS: scripts/install-cli.sh.
#
# `iex` takes no parameters, so the options are environment variables:
#   $env:SKILLS_REGISTRY_VERSION = '3.0.0'     install exactly this release (3.0.0 or later, any major)
#   $env:SKILLS_REGISTRY_INSTALL_DIR = 'C:\x'  install there (default $env:LOCALAPPDATA\Programs\skills-registry)
#   $env:SKILLS_REGISTRY_VERIFY_ATTESTATION = '1'  also verify the build provenance (needs gh, logged in)
#   $env:SKILLS_REGISTRY_NO_MODIFY_PATH = '1'  do not change the user's PATH (print how to instead)
#   $env:SKILLS_REGISTRY_CPU = 'ARM64'         take this architecture's binary (AMD64 or ARM64) instead
#                                              of the detected one
# For testing: $env:SKILLS_REGISTRY_CLI_BASE_URL replaces
# https://github.com/ai-pipes/mcp-registry/releases/download (a URL or a local directory holding
# v<x.y.z>\<assets>, and releases.json in the shape of GitHub's release list, which then replaces
# the list). An error stops the script with a message; with -File or -Command the exit code is 1.

& {
Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # Invoke-WebRequest in 5.1 is slow with the progress bar

# The major this installer belongs to: it installs the newest release of it.
$Major = '3'
$Repo = 'ai-pipes/mcp-registry'

function Say([string]$text) { Write-Host $text }
function Step([string]$text) { Write-Host ''; Write-Host "==> $text" }
function Fail([string]$text) { throw "skills-registry installer: $text" }

if ($PSVersionTable.PSVersion.Major -lt 5 -or ($PSVersionTable.PSVersion.Major -eq 5 -and $PSVersionTable.PSVersion.Minor -lt 1)) {
  Fail "PowerShell 5.1 or later is needed, this is $($PSVersionTable.PSVersion)"
}
if ($PSVersionTable.PSEdition -eq 'Core' -and -not $IsWindows) {
  Fail 'this is the installer for Windows; on Linux and macOS run: curl -fsSL https://raw.githubusercontent.com/ai-pipes/mcp-registry/v3.1.0/scripts/install-cli.sh | sh'
}

$version = $env:SKILLS_REGISTRY_VERSION
if (-not [string]::IsNullOrEmpty($version)) {
  $version = $version.TrimStart('v')
  if ($version -notmatch '^(\d+)\.\d+\.\d+$') { Fail "SKILLS_REGISTRY_VERSION must look like 3.0.0, got '$version'" }
  if ([int]$Matches[1] -lt 3) { Fail "the client CLI is released from 3.0.0 on, not $version" }
}

# Windows sets PROCESSOR_ARCHITECTURE for every process it starts, so a caller cannot choose the
# binary through it: SKILLS_REGISTRY_CPU does that.
$cpu = $env:SKILLS_REGISTRY_CPU
if ([string]::IsNullOrEmpty($cpu)) { $cpu = $env:PROCESSOR_ARCHITEW6432 } # set when a 32-bit PowerShell runs on a 64-bit Windows
if ([string]::IsNullOrEmpty($cpu)) { $cpu = $env:PROCESSOR_ARCHITECTURE }
# Neither variable set (a stripped environment): ask the OS (.NET Framework 4.7.1+ and .NET).
if ([string]::IsNullOrEmpty($cpu)) {
  try { $cpu = ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture).ToString().ToUpperInvariant() -replace '^X64$', 'AMD64' } catch { $cpu = '' }
}
switch ($cpu) {
  'AMD64' { $arch = 'amd64' }
  'ARM64' { $arch = 'arm64' }
  default { Fail "unsupported architecture: '$cpu' (binaries exist for AMD64 and ARM64)" }
}
$asset = "skills-registry-windows-$arch.exe"

$root = $env:SKILLS_REGISTRY_CLI_BASE_URL
if ([string]::IsNullOrEmpty($root)) {
  $root = "https://github.com/$Repo/releases/download"
  $releases = "https://api.github.com/repos/$Repo/releases?per_page=100"
} else {
  $root = $root.TrimEnd('/', '\')
  $releases = "$root/releases.json"
}

$dir = $env:SKILLS_REGISTRY_INSTALL_DIR
if ([string]::IsNullOrEmpty($dir)) {
  if ([string]::IsNullOrEmpty($env:LOCALAPPDATA)) { Fail 'LOCALAPPDATA is not set: choose a directory with SKILLS_REGISTRY_INSTALL_DIR' }
  $dir = Join-Path $env:LOCALAPPDATA 'Programs\skills-registry'
}
$dir = [System.IO.Path]::GetFullPath($dir).TrimEnd('\')
$target = Join-Path $dir 'skills-registry.exe'

$attest = $env:SKILLS_REGISTRY_VERIFY_ATTESTATION -eq '1'
if ($attest -and -not (Get-Command gh -ErrorAction SilentlyContinue)) {
  Fail 'SKILLS_REGISTRY_VERIFY_ATTESTATION needs the GitHub CLI (gh, https://cli.github.com); install it or unset the variable'
}

if ($root -match '^https?://') {
  # Windows PowerShell 5.1 may default to TLS 1.0; GitHub needs 1.2.
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
}
# Fetch <URL or local path> <destination>: $true, or $false when it cannot be had.
function Fetch([string]$from, [string]$dest) {
  if ($from -match '^https?://') {
    try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 600 -Uri $from -OutFile $dest; return $true }
    catch { Write-Host "  $($_.Exception.Message)"; return $false }
  }
  $local = $from -replace '/', '\'
  if (-not (Test-Path -LiteralPath $local -PathType Leaf)) { return $false }
  Copy-Item -LiteralPath $local -Destination $dest
  return $true
}

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("skills-registry-install-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
$staged = $null
try {
  if ([string]::IsNullOrEmpty($version)) {
    Step "Finding the newest $Major.x release"
    $listFile = Join-Path $tmp 'releases.json'
    if (-not (Fetch $releases $listFile)) {
      Fail "cannot read the release list $releases (GitHub allows 60 such requests an hour without a token: try again later, or name a release with `$env:SKILLS_REGISTRY_VERSION = 'x.y.z'; https://github.com/$Repo/releases)"
    }
    try { $list = ConvertFrom-Json -InputObject ([System.IO.File]::ReadAllText($listFile)) }
    catch { Fail "the release list $releases is not JSON" }
    $best = $null
    foreach ($r in @($list)) {
      if ($null -eq $r) { continue }
      $tag = [string]$r.tag_name
      if ($r.draft -or $r.prerelease -or $tag -notmatch "^v$Major\.\d+\.\d+$") { continue }
      if (-not (@($r.assets) | Where-Object { $_ -and $_.name -ceq $asset })) { continue }
      $v = [version]$tag.Substring(1)
      if ($null -eq $best -or $v -gt $best) { $best = $v }
    }
    if ($null -eq $best) {
      Fail "the release list names no $Major.x release with ${asset}: name one with `$env:SKILLS_REGISTRY_VERSION = 'x.y.z' (https://github.com/$Repo/releases)"
    }
    $version = $best.ToString()
    Say $version
  }

  $current = $null
  if (Test-Path -LiteralPath $target -PathType Leaf) {
    try {
      $out = (& $target --version | Out-String).Trim()
      if ($out -match '^skills-registry (\d+\.\d+\.\d+)$') { $current = $Matches[1] }
    } catch { $current = $null }
  }

  if ($current -eq $version) {
    Step "skills-registry $version is already installed in ${dir}: up to date"
  } else {
    $base = "$root/v$version"
    Step "Downloading $asset $version"
    $sums = Join-Path $tmp 'SHA256SUMS'
    $exe = Join-Path $tmp $asset
    if (-not (Fetch "$base/SHA256SUMS" $sums)) { Fail "cannot download $base/SHA256SUMS" }
    if (-not (Fetch "$base/$asset" $exe)) { Fail "cannot download $base/$asset" }
    Say "from $base"

    Step 'Checking its SHA-256 against SHA256SUMS'
    $wanted = @()
    foreach ($line in [System.IO.File]::ReadAllLines($sums)) {
      if ($line -match '^([0-9A-Fa-f]{64}) [ *](.+?)\s*$' -and $Matches[2] -ceq $asset) { $wanted += $Matches[1].ToLowerInvariant() }
    }
    if ($wanted.Count -eq 0) { Fail "SHA256SUMS has no entry for $asset" }
    if ($wanted.Count -gt 1) { Fail "SHA256SUMS has more than one entry for $asset" }
    $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash.ToLowerInvariant()
    if ($got -ne $wanted[0]) { Fail "checksum mismatch for ${asset}: SHA256SUMS says $($wanted[0]), the download is $got; nothing was installed" }
    Say "ok ($got)"

    if ($attest) {
      Step 'Verifying the build provenance (gh attestation verify)'
      & gh attestation verify $exe -R $Repo --source-ref "refs/tags/v$version"
      if ($LASTEXITCODE -ne 0) { Fail "gh attestation verify refused $asset; nothing was installed" }
    }

    try { $printed = (& $exe --version | Out-String).Trim() }
    catch { Fail "the downloaded binary does not run here: $($_.Exception.Message)" }
    if ($LASTEXITCODE -ne 0) { Fail "the downloaded binary does not run here (exit $LASTEXITCODE)" }
    if ($printed -cne "skills-registry $version") { Fail "the downloaded binary reports '$printed', expected 'skills-registry $version'; nothing was installed" }

    Step "Installing into $dir"
    try { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    catch { Fail "cannot create ${dir}: $($_.Exception.Message)" }
    # Copy next to the target, then replace it: a failure before the replace leaves the old one.
    $staged = Join-Path $dir ".skills-registry.install.$PID.exe"
    try {
      [System.IO.File]::Copy($exe, $staged, $true)
      if (Test-Path -LiteralPath $target -PathType Leaf) {
        [System.IO.File]::Replace($staged, $target, [NullString]::Value)
      } else {
        [System.IO.File]::Move($staged, $target)
      }
    } catch {
      Fail "cannot write $target (is skills-registry running?): $($_.Exception.GetBaseException().Message)"
    }
    $staged = $null
    if ($current) { Say "updated $current -> ${version}: $target" } else { Say "installed $target" }
    Say ((& $target --version | Out-String).Trim())
  }

  $onSessionPath = @($env:Path -split ';' | Where-Object { $_.TrimEnd('\') -ieq $dir }).Count -gt 0
  if ($env:SKILLS_REGISTRY_NO_MODIFY_PATH -eq '1') {
    if (-not $onSessionPath) {
      Say ''
      Say "warning: $dir is not on your PATH (SKILLS_REGISTRY_NO_MODIFY_PATH is set). Add it to the user PATH with:"
      Say "  [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';$dir', 'User')"
    }
  } else {
    # The user's PATH as stored (REG_EXPAND_SZ keeps %VARIABLES% unexpanded); only HKCU, never HKLM.
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
      $userPath = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
      $entries = @($userPath -split ';' | Where-Object { $_ -ne '' })
      $present = @($entries | Where-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') -ieq $dir }).Count -gt 0
      if ($present) {
        Say "$dir is on your user PATH"
      } else {
        $key.SetValue('Path', (($entries + $dir) -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
        # Tell running programs (Explorer, new terminals) that the environment changed.
        [Environment]::SetEnvironmentVariable('SKILLS_REGISTRY_INSTALLER', '1', 'User')
        [Environment]::SetEnvironmentVariable('SKILLS_REGISTRY_INSTALLER', $null, 'User')
        Say "added $dir to your user PATH (new terminals see it)"
      }
    } finally { $key.Close() }
    if (-not $onSessionPath) { $env:Path = "$env:Path;$dir" }
  }
  $found = Get-Command skills-registry -CommandType Application, ExternalScript -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($found -and $found.Path -ine $target) {
    Say ''
    Say "warning: another skills-registry comes first on your PATH: $($found.Path)"
    Say '  (skills-registry''s earlier TypeScript CLI? remove it from your PATH)'
  }

  Step 'Next: log in to your gateway'
  Say "Create a token on the gateway's Tokens page (My agents in the menu), then run:"
  Say '  skills-registry login <your gateway URL>'
  Say 'and paste the token (read without echo; on a pipe, from stdin). Then: skills-registry help'
  Say 'Update later with: skills-registry self-update (or run this installer again)'
} finally {
  if ($staged) { Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue }
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
}
