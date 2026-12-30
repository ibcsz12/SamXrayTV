#requires -Version 5.1
<#
.SYNOPSIS
One-shot installer for a Samsung Tizen TV from Windows (PowerShell 5.1+ / 7+).

.DESCRIPTION
Detects the Tizen version first (sdb capability -> platform_version), then dispatches:
  * Tizen 4.x  -> rootprobe4 WGT service + in-memory root scan + JS ELF loader
                  (needs Tizen Studio CLI 'tizen' plus build/tizen4/wgt);
  * Tizen 5.x  -> no universal public root; prints the research routes, or
                  -TryTizen5 runs the 4.x probe for diagnostics;
  * Tizen 6.0+ -> generates build/keys/private.pem (RSA-2048) with built-in .NET crypto
                  if missing, signs aroot/pkg.tar.gz (SHA-256, PKCS#1 v1.5), pushes
                  tv/ and aroot/ over sdb, installs systemd user units, starts the root hook.
All branches download geoip.dat / geosite.dat with native curl.exe when they are missing.

No OpenSSL and no Go/.NET SDK are required. Native tar.exe (Windows 10 1803+) is only
needed to unpack the release archive itself.

.EXAMPLE
.\scripts\install.ps1 192.168.1.50
.\scripts\install.ps1 192.168.1.50 -Sdb C:\tizen-studio\tools\sdb.exe
.\scripts\install.ps1 192.168.1.50 -Tizen C:\tizen-studio\tools\ide\bin\tizen.bat
.\scripts\install.ps1 192.168.1.50 -NoApp   # web panel/runtime only, skip TV app download
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [string]$TvIp,

    [string]$Sdb = "",

    [string]$Tizen = "",

    [string]$TizenProfile = "samxraytv",

    [switch]$TryTizen5,

    [switch]$EnableSdbProxy,

    [switch]$EnableDebugShell,

    [switch]$NoApp,

    [string]$BuildDir = ""
)

$ErrorActionPreference = "Stop"

$ScriptDir = $PSScriptRoot
$Root = Split-Path -Parent $ScriptDir
if (-not $BuildDir) { $BuildDir = Join-Path $Root "build" }

$AppDir = "/opt/usr/home/owner/share/samxraytv"
$UnitDir = "/opt/usr/home/owner/.config/systemd/user"
$StageScript = "/home/owner/share/tmp/sdk_tools/.samxraytv-install.sh"
$Utf8NoBom = [System.Text.UTF8Encoding]::new($false)
$ToolsDir = [System.IO.Path]::Combine($BuildDir, "tools")
$SdbVersion = "4.2.36"
$TizenCliVersion = "6.1"
$SdbUrl = "https://download.tizen.org/sdk/tizenstudio/official/binary/sdb_${SdbVersion}_windows-64.zip"
$TizenCliUrl = "https://download.tizen.org/sdk/Installer/tizen-studio_${TizenCliVersion}/web-cli_Tizen_Studio_${TizenCliVersion}_windows-64.exe"
$AppPackageId = "samxrayapp.app"
$AppUrl = "https://github.com/ibcsz12/SamXrayTV/releases/latest/download/samxraytv-app.wgt"

$script:SdbExe = $null
$script:CurlExe = $null
$script:TizenExe = $null
$script:Serial = $null
$script:LastExitCode = 0
$script:PanelPass = ""
$script:ProbeToken = ""
$script:Tv4ApiV2 = $false

function Fail([string]$Message) {
    [Console]::Error.WriteLine("error: $Message")
    exit 1
}

function Write-TextLf([string]$Path, [string]$Text) {
    # TV-side scripts and systemd units must be LF + UTF-8 without BOM.
    $normalized = $Text -replace "`r`n", "`n" -replace "`r", "`n"
    [System.IO.File]::WriteAllText($Path, $normalized, $Utf8NoBom)
}

function Write-SecretFile([string]$Path, [string]$Text) {
    $bytes = [System.Text.Encoding]::UTF8.GetBytes($Text)
    [System.IO.File]::WriteAllBytes($Path, $bytes)
}

function New-RandomSecret([int]$ByteCount) {
    $buf = New-Object byte[] $ByteCount
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($buf) } finally { $rng.Dispose() }
    return (($buf | ForEach-Object { $_.ToString("x2") }) -join "")
}

function Convert-SecureStringToText([System.Security.SecureString]$Secure) {
    if (-not $Secure) { return "" }
    $bstr = [System.Runtime.InteropServices.Marshal]::SecureStringToBSTR($Secure)
    try { return [System.Runtime.InteropServices.Marshal]::PtrToStringUni($bstr) }
    finally { [System.Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstr) }
}

function Initialize-PanelPass {
    $pass = $env:PANEL_PASS
    $interactive = $true
    try { if ([Console]::IsInputRedirected) { $interactive = $false } } catch { }
    if (-not $pass -and $interactive) {
        Write-Host "==> set the web panel password for http://${TvIp}:18080"
        while ($true) {
            $s1 = Read-Host "==> panel password (empty = generate)" -AsSecureString
            $p1 = Convert-SecureStringToText $s1
            if (-not $p1) { break }
            $s2 = Read-Host "==> repeat panel password" -AsSecureString
            $p2 = Convert-SecureStringToText $s2
            if ($p1 -ceq $p2) { $pass = $p1; break }
            Write-Host "passwords do not match"
        }
    }
    $passFile = Join-Path $BuildDir "panel.pass"
    if (-not $pass) {
        if (-not $interactive -and (Test-Path -LiteralPath $passFile -PathType Leaf)) {
            $existing = [System.IO.File]::ReadAllText($passFile).Trim()
            if ($existing) { $pass = $existing }
        }
        if (-not $pass) {
            $pass = New-RandomSecret 8
            Write-Host "==> generated panel password: $pass (saved in $passFile)"
        }
    }
    if (-not $pass) { Fail "empty panel password" }
    Write-SecretFile $passFile $pass
    $script:PanelPass = $pass
}

function Initialize-ProbeToken {
    $tokenFile = Join-Path $BuildDir "probe.token"
    $tok = $env:ROOTPROBE_TOKEN
    if (-not $tok -and (Test-Path -LiteralPath $tokenFile -PathType Leaf)) {
        $tok = [System.IO.File]::ReadAllText($tokenFile).Trim()
    }
    if (-not $tok) { $tok = New-RandomSecret 16 }
    if (-not $tok) { Fail "empty root probe token" }
    Write-SecretFile $tokenFile $tok
    $script:ProbeToken = $tok
}

function Resolve-SdbPath([string]$Explicit) {
    $candidates = New-Object System.Collections.Generic.List[string]
    if ($Explicit) { $candidates.Add($Explicit) }
    if ($env:SDB) { $candidates.Add($env:SDB) }
    $candidates.Add((Join-Path (Get-Location).Path "sdb.exe"))
    $candidates.Add("C:\tizen-studio\tools\sdb.exe")
    if ($env:TIZEN_STUDIO_HOME) {
        $candidates.Add((Join-Path $env:TIZEN_STUDIO_HOME "tools\sdb.exe"))
    }
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path -LiteralPath $candidate -PathType Leaf)) {
            return (Resolve-Path -LiteralPath $candidate).Path
        }
    }
    foreach ($name in @("sdb.exe", "sdb")) {
        $cmd = Get-Command $name -ErrorAction SilentlyContinue
        if ($cmd) { return $cmd.Source }
    }
    Write-Host "==> sdb.exe not found; downloading Tizen SDB $SdbVersion"
    if (-not (Test-Path -LiteralPath $ToolsDir -PathType Container)) {
        New-Item -ItemType Directory -Path $ToolsDir -Force | Out-Null
    }
    $localSdb = Join-Path $ToolsDir "sdb.exe"
    if (-not (Test-Path -LiteralPath $localSdb -PathType Leaf)) {
        $zip = Join-Path $ToolsDir "sdb_${SdbVersion}_windows-64.zip"
        if (-not (Test-Path -LiteralPath $zip -PathType Leaf)) {
            Invoke-Curl @("-fL", "--retry", "3", "-o", "$zip.part", $SdbUrl) | Out-Null
            Move-Item -LiteralPath "$zip.part" -Destination $zip -Force
        }
        $extract = Join-Path $ToolsDir ".sdb-extract"
        if (Test-Path -LiteralPath $extract) { Remove-Item -LiteralPath $extract -Recurse -Force }
        Expand-Archive -LiteralPath $zip -DestinationPath $extract -Force
        $found = Get-ChildItem -LiteralPath $extract -Recurse -Filter "sdb.exe" -File | Select-Object -First 1
        if (-not $found) { Fail "sdb.exe missing in $zip" }
        Copy-Item -LiteralPath $found.FullName -Destination $localSdb -Force
        Remove-Item -LiteralPath $extract -Recurse -Force
    }
    Write-Host "    sdb ready: $localSdb"
    return $localSdb
}

function Resolve-CurlExe {
    if ($env:SystemRoot) {
        $native = Join-Path $env:SystemRoot "System32\curl.exe"
        if (Test-Path -LiteralPath $native -PathType Leaf) { return $native }
    }
    $cmd = Get-Command "curl.exe" -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    Fail "curl.exe not found (native curl.exe ships with Windows 10 1803+ and Windows 11)"
}

function Resolve-TizenPath([string]$Explicit) {
    $candidates = New-Object System.Collections.Generic.List[string]
    if ($Explicit) { $candidates.Add($Explicit) }
    if ($env:TIZEN) { $candidates.Add($env:TIZEN) }
    $candidates.Add((Join-Path (Get-Location).Path "tizen.bat"))
    $candidates.Add((Join-Path (Get-Location).Path "tizen"))
    $candidates.Add("C:\tizen-studio\tools\ide\bin\tizen.bat")
    if ($env:TIZEN_STUDIO_HOME) {
        $candidates.Add((Join-Path $env:TIZEN_STUDIO_HOME "tools\ide\bin\tizen.bat"))
    }
    if ($env:USERPROFILE) {
        $candidates.Add((Join-Path $env:USERPROFILE "tizen-studio\tools\ide\bin\tizen.bat"))
    }
    if ($env:HOME) {
        $candidates.Add((Join-Path $env:HOME "tizen-studio/tools/ide/bin/tizen"))
    }
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path -LiteralPath $candidate -PathType Leaf)) {
            return (Resolve-Path -LiteralPath $candidate).Path
        }
    }
    foreach ($name in @("tizen.bat", "tizen")) {
        $cmd = Get-Command $name -ErrorAction SilentlyContinue
        if ($cmd -and $cmd.Path) { return $cmd.Path }
    }
    Write-Host "==> Tizen CLI not found; downloading Tizen Studio web-cli $TizenCliVersion (about 280 MB)"
    if (-not (Test-Path -LiteralPath $ToolsDir -PathType Container)) {
        New-Item -ItemType Directory -Path $ToolsDir -Force | Out-Null
    }
    $dest = Join-Path $ToolsDir "tizen-studio"
    $tizenBat = Join-Path $dest "tools\ide\bin\tizen.bat"
    if (-not (Test-Path -LiteralPath $tizenBat -PathType Leaf)) {
        $installer = Join-Path $ToolsDir "web-cli_Tizen_Studio_${TizenCliVersion}_windows-64.exe"
        if (-not (Test-Path -LiteralPath $installer -PathType Leaf)) {
            Invoke-Curl @("-fL", "--retry", "3", "-o", "$installer.part", $TizenCliUrl) | Out-Null
            Move-Item -LiteralPath "$installer.part" -Destination $installer -Force
        }
        Write-Host "==> installing Tizen Studio CLI into $dest"
        $proc = Start-Process -FilePath $installer -ArgumentList @("--accept-license", "`"$dest`"") -Wait -PassThru -NoNewWindow
        if ($proc.ExitCode -ne 0) { Fail "Tizen Studio CLI installation failed (exit $($proc.ExitCode))" }
    }
    if (-not (Test-Path -LiteralPath $tizenBat -PathType Leaf)) {
        Fail "tizen CLI missing after install: $tizenBat"
    }
    Write-Host "    tizen CLI ready: $tizenBat"
    return $tizenBat
}

function Invoke-Tizen([string[]]$Arguments, [switch]$AllowFail) {
    $old = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        $output = & $script:TizenExe @Arguments 2>&1
        $code = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $old
    }
    $script:LastExitCode = $code
    $text = (($output | ForEach-Object { "$_" }) -join "`n")
    $text = $text -replace "`r`n", "`n" -replace "`r", "`n"
    if (-not $AllowFail -and $code -ne 0) {
        if ($text) { [Console]::Error.WriteLine($text) }
        Fail ("tizen failed (" + $code + "): " + ($Arguments -join " "))
    }
    return $text
}

function Invoke-CurlCapture([string[]]$Arguments) {
    $old = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        $output = & $script:CurlExe @Arguments 2>&1
        $code = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $old
    }
    $text = (($output | ForEach-Object { "$_" }) -join "`n")
    $text = $text -replace "`r`n", "`n" -replace "`r", "`n"
    return @{ Code = $code; Output = $text }
}

function Get-SdbOutput([string[]]$Arguments) {
    $old = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        $output = & $script:SdbExe @Arguments 2>&1
    } finally {
        $ErrorActionPreference = $old
    }
    $text = (($output | ForEach-Object { "$_" }) -join "`n")
    return ($text -replace "`r`n", "`n" -replace "`r", "`n")
}

function New-GzipFile([string]$Source, [string]$Destination) {
    Add-Type -AssemblyName System.IO.Compression
    $in = [System.IO.File]::OpenRead($Source)
    try {
        $out = [System.IO.File]::Create($Destination)
        try {
            $gz = [System.IO.Compression.GZipStream]::new($out, [System.IO.Compression.CompressionMode]::Compress)
            try { $in.CopyTo($gz) } finally { $gz.Dispose() }
        } finally { $out.Dispose() }
    } finally { $in.Dispose() }
}

function Initialize-TizenProfile([string]$Dir) {
    $keys = Join-Path $Dir "keys"
    if (-not (Test-Path -LiteralPath $keys)) {
        New-Item -ItemType Directory -Path $keys -Force | Out-Null
    }
    $pwdPath = Join-Path $keys "tizen4.pwd"
    $p12Path = Join-Path $keys "tizen4-author.p12"
    if (-not (Test-Path -LiteralPath $pwdPath -PathType Leaf)) {
        $bytes = New-Object byte[] 12
        $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
        try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
        $newPass = -join ($bytes | ForEach-Object { $_.ToString("x2") })
        Write-TextLf $pwdPath $newPass
    }
    $pass = ([System.IO.File]::ReadAllText($pwdPath)).Trim()

    if (-not (Test-Path -LiteralPath $p12Path -PathType Leaf)) {
        Write-Host "==> creating Tizen author certificate ($p12Path)"
        $certName = "samxraytv-author-" + [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
        $out = Invoke-Tizen @("certificate", "-a", "samxraytv", "-f", $certName, "-p", $pass, "-c", "RU", "-n", "SamXrayTV", "-e", "samxraytv@example.com")
        $match = [regex]::Match($out, "has been generated in '([^']+)'")
        if (-not $match.Success) { Fail "tizen certificate did not report an output directory" }
        $genFile = Join-Path $match.Groups[1].Value ($certName + ".p12")
        if (-not (Test-Path -LiteralPath $genFile -PathType Leaf)) { Fail "certificate not found after tizen certificate: $genFile" }
        Copy-Item -LiteralPath $genFile -Destination $p12Path -Force
    }

    $list = Invoke-Tizen @("security-profiles", "list") -AllowFail
    $profilePattern = "(?m)^" + [regex]::Escape($TizenProfile) + "\s"
    if ($list -notmatch $profilePattern) {
        Write-Host "==> adding Tizen security profile '$TizenProfile'"
        $null = Invoke-Tizen @("security-profiles", "add", "-f", "-n", $TizenProfile, "-a", $p12Path, "-p", $pass)
    }
}

function Write-Tizen5Guide {
    $text = @'
Tizen 5.x: no universal public root exists as of 2026.

What is known:
  * The Tizen 4.x WGT probe does not reach cred on Tizen 5.0: cred lives in the
    blocked 0x40000000-0x60000000 window, while /dev/sdp_mem only exposes
    0x60000000-0x80000000 (checked on UE50RU7179, T-MSLDEUC-1500.9, kernel 4.1.10).
  * Research route (fabge/musel-tizen-research): an owner-signed app reads
    /dev/sdp_mem, borrows the cred pointer of a uid-0 worker daemon
    (task_struct + 0x26c) and calls capset. uid 0 + SMACK System, volatile per
    boot, no persistence, no ready-to-run tool. A naive autoroot attempt
    panicked the kernel on that TV.
  * 2019 Muse.M only (e.g. GQ65Q70RGTXZG, T-MSMDEUC-1500.9):
    Luminger/samsung-tv-usb-root (exFAT USB exploit, AGPL-3.0).

Options:
  * Re-run with -TryTizen5 to install the same rootprobe4 WGT service and read
    /diag and /tmp/rootprobe-escalate.log on the TV. If the cred scan succeeds on
    your firmware, the installer continues; otherwise it stops with diagnostics.
  * On Muse.M use the USB exploit repos above instead.
'@
    [Console]::Error.WriteLine($text)
}

function Wait-Tizen4Root([int]$Attempts) {
    for ($i = 0; $i -lt $Attempts; $i++) {
        $resp = Invoke-CurlCapture @("-fsS", "--noproxy", "*", "-m", "3", "-H", "X-Rootprobe-Token: $($script:ProbeToken)", "http://${TvIp}:18734/diag")
        if ($resp.Code -eq 0 -and $resp.Output -match "(?m)^root=true$") {
            $script:Tv4ApiV2 = [bool]($resp.Output -match "(?m)^api=2$")
            return $resp.Output
        }
        Start-Sleep -Seconds 1
    }
    return $null
}

function Invoke-Tv4Exec([string]$Script) {
    $common = @("-fsS", "--noproxy", "*", "-m", "25", "-H", "X-Rootprobe-Token: $($script:ProbeToken)")
    if ($script:Tv4ApiV2) {
        $resp = Invoke-CurlCapture ($common + @("--data-urlencode", "cmd=$Script", "http://${TvIp}:18734/exec"))
    } else {
        $resp = Invoke-CurlCapture ($common + @("-G", "--data-urlencode", "cmd=$Script", "http://${TvIp}:18734/exec"))
    }
    if ($resp.Code -ne 0) { Fail "TV /exec request failed: $($resp.Output)" }
    if ($resp.Output -notmatch "(?m)^rc=0$") { Fail "TV command failed:`n$($resp.Output)" }
}

# ---------------------------------------------------------------------------
# Minimal ASN.1 DER encoder/decoder for RSA keys (no external dependencies)
# ---------------------------------------------------------------------------

function ConvertTo-DerLength([int]$Length) {
    if ($Length -lt 0x80) {
        return ,([byte[]]@([byte]$Length))
    }
    $bytes = New-Object System.Collections.Generic.List[byte]
    $n = $Length
    while ($n -gt 0) {
        $bytes.Insert(0, [byte]($n -band 0xFF))
        $n = $n -shr 8
    }
    $out = New-Object System.Collections.Generic.List[byte]
    $out.Add([byte](0x80 -bor $bytes.Count))
    $out.AddRange($bytes)
    return ,$out.ToArray()
}

function New-DerTlv([byte]$Tag, [byte[]]$Value) {
    $len = ConvertTo-DerLength $Value.Length
    $out = New-Object System.Collections.Generic.List[byte]
    $out.Add($Tag)
    $out.AddRange([byte[]]$len)
    $out.AddRange([byte[]]$Value)
    return ,$out.ToArray()
}

function New-DerInteger([byte[]]$UnsignedBigEndian) {
    $i = 0
    while ($i -lt ($UnsignedBigEndian.Length - 1) -and $UnsignedBigEndian[$i] -eq 0) { $i++ }
    $trim = [byte[]]$UnsignedBigEndian[$i..($UnsignedBigEndian.Length - 1)]
    $value = New-Object System.Collections.Generic.List[byte]
    if (($trim[0] -band 0x80) -ne 0) { $value.Add(0) }
    $value.AddRange($trim)
    return ,(New-DerTlv 0x02 $value.ToArray())
}

function ConvertTo-Pkcs1PrivateDer([System.Security.Cryptography.RSAParameters]$Params) {
    $fields = @(
        [byte[]]@(0),
        $Params.Modulus,
        $Params.Exponent,
        $Params.D,
        $Params.P,
        $Params.Q,
        $Params.DP,
        $Params.DQ,
        $Params.InverseQ
    )
    $body = New-Object System.Collections.Generic.List[byte]
    foreach ($field in $fields) {
        $body.AddRange([byte[]](New-DerInteger ([byte[]]$field)))
    }
    return ,(New-DerTlv 0x30 $body.ToArray())
}

function ConvertTo-SpkiPublicDer([System.Security.Cryptography.RSAParameters]$Params) {
    # SEQUENCE { SEQUENCE { OID rsaEncryption, NULL }, BIT STRING { RSAPublicKey } }
    $algId = [byte[]]@(0x30, 0x0D, 0x06, 0x09, 0x2A, 0x86, 0x48, 0x86, 0xF7, 0x0D, 0x01, 0x01, 0x01, 0x05, 0x00)
    $pubBody = New-Object System.Collections.Generic.List[byte]
    $pubBody.AddRange([byte[]](New-DerInteger ([byte[]]$Params.Modulus)))
    $pubBody.AddRange([byte[]](New-DerInteger ([byte[]]$Params.Exponent)))
    $rsaPublicKey = New-DerTlv 0x30 $pubBody.ToArray()

    $bits = New-Object System.Collections.Generic.List[byte]
    $bits.Add(0)
    $bits.AddRange([byte[]]$rsaPublicKey)
    $bitString = New-DerTlv 0x03 $bits.ToArray()

    $body = New-Object System.Collections.Generic.List[byte]
    $body.AddRange($algId)
    $body.AddRange([byte[]]$bitString)
    return ,(New-DerTlv 0x30 $body.ToArray())
}

function ConvertTo-Pem([string]$Label, [byte[]]$Der) {
    $b64 = [Convert]::ToBase64String($Der)
    $lines = New-Object System.Collections.Generic.List[string]
    for ($i = 0; $i -lt $b64.Length; $i += 64) {
        $lines.Add($b64.Substring($i, [Math]::Min(64, $b64.Length - $i)))
    }
    return "-----BEGIN $Label-----`n" + ($lines -join "`n") + "`n-----END $Label-----`n"
}

function Read-DerTlv([byte[]]$Data, [int]$Offset) {
    if ($Offset + 2 -gt $Data.Length) { Fail "truncated DER key" }
    $tag = [int]$Data[$Offset]
    $pos = $Offset + 1
    $len = [int]$Data[$pos]
    $pos++
    if (($len -band 0x80) -ne 0) {
        $count = $len -band 0x7F
        $len = 0
        for ($i = 0; $i -lt $count; $i++) {
            $len = ($len -shl 8) -bor [int]$Data[$pos]
            $pos++
        }
    }
    if ($pos + $len -gt $Data.Length) { Fail "truncated DER key value" }
    $value = New-Object byte[] $len
    if ($len -gt 0) { [Array]::Copy($Data, $pos, $value, 0, $len) }
    return @{ Tag = $tag; Value = $value; Next = ($pos + $len) }
}

function ConvertFrom-DerInteger([byte[]]$Bytes) {
    $i = 0
    while ($i -lt ($Bytes.Length - 1) -and $Bytes[$i] -eq 0) { $i++ }
    return ,([byte[]]$Bytes[$i..($Bytes.Length - 1)])
}

function Read-PemDer([string]$Text, [string]$Label) {
    $pattern = "-----BEGIN " + [regex]::Escape($Label) + "-----(.*?)-----END " + [regex]::Escape($Label) + "-----"
    $match = [regex]::Match($Text, $pattern, [System.Text.RegularExpressions.RegexOptions]::Singleline)
    if (-not $match.Success) { Fail "private key is not PEM ($Label)" }
    $b64 = ($match.Groups[1].Value -replace "\s", "")
    return ,([Convert]::FromBase64String($b64))
}

function ConvertFrom-Pkcs1PrivateDer([byte[]]$Der) {
    $seq = Read-DerTlv $Der 0
    if ($seq.Tag -ne 0x30) { Fail "unexpected RSA private key DER" }
    $body = [byte[]]$seq.Value
    $pos = 0
    $ints = New-Object System.Collections.Generic.List[byte[]]
    while ($pos -lt $body.Length) {
        $tlv = Read-DerTlv $body $pos
        if ($tlv.Tag -ne 0x02) { Fail "unexpected RSA private key field" }
        $ints.Add([byte[]]$tlv.Value)
        $pos = $tlv.Next
    }
    if ($ints.Count -lt 9) { Fail "incomplete RSA private key" }
    $p = New-Object System.Security.Cryptography.RSAParameters
    $p.Modulus = ConvertFrom-DerInteger $ints[1]
    $p.Exponent = ConvertFrom-DerInteger $ints[2]
    $p.D = ConvertFrom-DerInteger $ints[3]
    $p.P = ConvertFrom-DerInteger $ints[4]
    $p.Q = ConvertFrom-DerInteger $ints[5]
    $p.DP = ConvertFrom-DerInteger $ints[6]
    $p.DQ = ConvertFrom-DerInteger $ints[7]
    $p.InverseQ = ConvertFrom-DerInteger $ints[8]
    return $p
}

function Get-RsaParametersFromPem([string]$Text) {
    if ($Text -match "-----BEGIN PRIVATE KEY-----") {
        # PKCS#8: SEQUENCE { version, AlgorithmIdentifier, OCTET STRING(pkcs1) }
        $der = Read-PemDer $Text "PRIVATE KEY"
        $outer = Read-DerTlv $der 0
        $body = [byte[]]$outer.Value
        $pos = 0
        $octets = $null
        while ($pos -lt $body.Length) {
            $tlv = Read-DerTlv $body $pos
            if ($tlv.Tag -eq 0x04) { $octets = [byte[]]$tlv.Value }
            $pos = $tlv.Next
        }
        if (-not $octets) { Fail "cannot parse PKCS#8 private key" }
        return ConvertFrom-Pkcs1PrivateDer $octets
    }
    if ($Text -match "-----BEGIN RSA PRIVATE KEY-----") {
        return ConvertFrom-Pkcs1PrivateDer (Read-PemDer $Text "RSA PRIVATE KEY")
    }
    Fail "unsupported private key PEM (expected PKCS#1 or PKCS#8)"
}

function Initialize-Signing([string]$Dir) {
    $keysDir = Join-Path $Dir "keys"
    $arootDir = Join-Path $Dir "aroot"
    $pkgPath = Join-Path $arootDir "pkg.tar.gz"
    if (-not (Test-Path -LiteralPath $pkgPath -PathType Leaf)) {
        Fail "missing $pkgPath (unpack a release archive or build first)"
    }
    if (-not (Test-Path -LiteralPath $keysDir)) {
        New-Item -ItemType Directory -Path $keysDir -Force | Out-Null
    }
    $privPath = Join-Path $keysDir "private.pem"
    $pubPath = Join-Path $keysDir "public.pem"
    $arootPubPath = Join-Path $arootDir "public.pem"
    $sigPath = Join-Path $arootDir "pkg.tar.gz.signature"

    try {
        $rsa = [System.Security.Cryptography.RSA]::Create(2048)
    } catch {
        # Windows PowerShell 5.1 on .NET Framework may not expose RSA.Create(int).
        $rsa = New-Object System.Security.Cryptography.RSACryptoServiceProvider 2048
    }
    try {
        if (Test-Path -LiteralPath $privPath -PathType Leaf) {
            $params = Get-RsaParametersFromPem ([System.IO.File]::ReadAllText($privPath))
            $rsa.ImportParameters($params)
        } else {
            Write-Host "==> generating signing key: $privPath (RSA-2048)"
            $params = $rsa.ExportParameters($true)
            $privPem = ConvertTo-Pem "RSA PRIVATE KEY" (ConvertTo-Pkcs1PrivateDer $params)
            Write-TextLf $privPath $privPem
        }

        $pubParams = $rsa.ExportParameters($false)
        $pubPem = ConvertTo-Pem "PUBLIC KEY" (ConvertTo-SpkiPublicDer $pubParams)
        Write-TextLf $pubPath $pubPem
        Write-TextLf $arootPubPath $pubPem

        $pkgBytes = [System.IO.File]::ReadAllBytes($pkgPath)
        $sig = $rsa.SignData(
            $pkgBytes,
            [System.Security.Cryptography.HashAlgorithmName]::SHA256,
            [System.Security.Cryptography.RSASignaturePadding]::Pkcs1)
        $verified = $rsa.VerifyData(
            $pkgBytes,
            $sig,
            [System.Security.Cryptography.HashAlgorithmName]::SHA256,
            [System.Security.Cryptography.RSASignaturePadding]::Pkcs1)
        if (-not $verified) { Fail "signature verification failed" }
        [System.IO.File]::WriteAllBytes($sigPath, $sig)
        Write-Host "==> signed: $pkgPath"
    } finally {
        $rsa.Dispose()
    }
}

# ---------------------------------------------------------------------------
# SDB helpers
# ---------------------------------------------------------------------------

function Invoke-Sdb([string[]]$Arguments, [switch]$AllowFail, [switch]$Quiet) {
    $old = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        if ($Quiet) {
            $null = & $script:SdbExe @Arguments 2>&1
        } else {
            & $script:SdbExe @Arguments
        }
        $code = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $old
    }
    if (-not $AllowFail -and $code -ne 0) {
        Fail ("sdb failed (" + $code + "): " + ($Arguments -join " "))
    }
    return $code
}

function Connect-Tv([string]$Ip) {
    foreach ($port in @(26101, 26102)) {
        Invoke-Sdb -Arguments @("connect", "${Ip}:${port}") -AllowFail -Quiet | Out-Null
    }
    $devices = ""
    $old = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        $devices = (& $script:SdbExe devices 2>$null) -join "`n"
    } finally {
        $ErrorActionPreference = $old
    }
    foreach ($port in @(26101, 26102)) {
        $addr = "${Ip}:${port}"
        $pattern = "(?m)^" + [regex]::Escape($addr) + "\s+device\b"
        if ($devices -match $pattern) { return $addr }
    }
    Write-Host $devices
    Fail "sdb: TV $Ip is not reachable on 26101/26102"
}

function Push-TvFile([string]$LocalPath, [string]$RemotePath) {
    Invoke-Sdb -Arguments @("-s", $script:Serial, "push", $LocalPath, $RemotePath) -Quiet | Out-Null
}

function Invoke-TvSh([string]$ScriptText) {
    $tmp = Join-Path $BuildDir ".tv_step.sh"
    Write-TextLf $tmp $ScriptText
    Push-TvFile $tmp $StageScript
    $cmd = ". $StageScript"
    $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($cmd))
    $arg = '0 appinstall tpk new2.tpk`printf${IFS}%s${IFS}' + $b64 + '|base64${IFS}-d|bash`.tpk'
    Invoke-Sdb -Arguments @("-s", $script:Serial, "shell", $arg) -AllowFail -Quiet | Out-Null
    Start-Sleep -Seconds 3
}

function Invoke-Curl([string[]]$Arguments, [switch]$AllowFail) {
    $old = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        & $script:CurlExe @Arguments
        $code = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $old
    }
    if (-not $AllowFail -and $code -ne 0) {
        Fail ("curl.exe failed (" + $code + "): " + ($Arguments -join " "))
    }
    return $code
}

# ---------------------------------------------------------------------------
# Install
# ---------------------------------------------------------------------------

function Install-TvApp {
    if ($NoApp) {
        Write-Host "==> TV app: skipped (-NoApp)"
        return
    }
    $script:TizenExe = Resolve-TizenPath $Tizen
    Initialize-TizenProfile $BuildDir
    $appDir = Join-Path $BuildDir "app"
    if (-not (Test-Path -LiteralPath $appDir -PathType Container)) {
        New-Item -ItemType Directory -Path $appDir -Force | Out-Null
    }
    $appUrl = $AppUrl
    if ($env:SAMXRAY_APP_URL) { $appUrl = $env:SAMXRAY_APP_URL }
    $wgt = $null
    $downloaded = $false
    if ($env:SAMXRAY_APP_WGT) {
        $wgt = $env:SAMXRAY_APP_WGT
        if (-not (Test-Path -LiteralPath $wgt -PathType Leaf)) {
            Fail "SAMXRAY_APP_WGT not found: $wgt"
        }
    } else {
        $wgt = Join-Path $appDir "samxraytv-app.wgt"
        Write-Host "==> downloading SamXrayTV TV app"
        $part = "$wgt.part"
        if (Test-Path -LiteralPath $part -PathType Leaf) { Remove-Item -LiteralPath $part -Force }
        $code = Invoke-Curl @("-fL", "--retry", "3", "-o", $part, $appUrl) -AllowFail
        if ($code -eq 0 -and (Test-Path -LiteralPath $part -PathType Leaf)) {
            Move-Item -LiteralPath $part -Destination $wgt -Force
            $downloaded = $true
        } else {
            if (Test-Path -LiteralPath $part -PathType Leaf) { Remove-Item -LiteralPath $part -Force }
            $fallback = $null
            foreach ($c in @((Join-Path $appDir "SamXrayTV.wgt"), (Join-Path $Root "release\samxraytv-app.wgt"))) {
                if (Test-Path -LiteralPath $c -PathType Leaf) { $fallback = $c; break }
            }
            if (-not $fallback) {
                Fail "could not download $appUrl (use -NoApp to skip, or set SAMXRAY_APP_WGT)"
            }
            $wgt = $fallback
            Write-Host "    download failed; using local $wgt"
        }
    }
    if ($downloaded) {
        $shaFile = Join-Path $appDir "samxraytv-app.wgt.sha256"
        $code = Invoke-Curl @("-fsSL", "--retry", "2", "-o", $shaFile, ($appUrl + ".sha256")) -AllowFail
        if ($code -eq 0 -and (Test-Path -LiteralPath $shaFile -PathType Leaf)) {
            $want = ((Get-Content -LiteralPath $shaFile -TotalCount 1) -split '\s+')[0].ToLowerInvariant()
            $got = (Get-FileHash -LiteralPath $wgt -Algorithm SHA256).Hash.ToLowerInvariant()
            if ($want -and $want -ne $got) {
                Remove-Item -LiteralPath $wgt -Force
                Fail "SamXrayTV TV app sha256 mismatch (want $want, got $got)"
            }
        }
    }
    Write-Host "==> installing SamXrayTV TV app on $TvIp"
    $wgtDir = Split-Path -Parent $wgt
    $wgtName = Split-Path -Leaf $wgt
    Push-Location $wgtDir
    try {
        $out = Invoke-Tizen @("install", "-n", $wgtName, "-s", $script:Serial) -AllowFail
    } finally {
        Pop-Location
    }
    if ($script:LastExitCode -eq 0 -and $out -match "install completed") {
        Write-Host "    TV app installed: $AppPackageId"
        return
    }
    Write-Host "    TV app install did not complete; retrying after uninstall"
    $null = Invoke-Tizen @("uninstall", "-p", $AppPackageId, "-s", $script:Serial) -AllowFail
    Push-Location $wgtDir
    try {
        $out = Invoke-Tizen @("install", "-n", $wgtName, "-s", $script:Serial) -AllowFail
    } finally {
        Pop-Location
    }
    if ($script:LastExitCode -eq 0 -and $out -match "install completed") {
        Write-Host "    TV app installed: $AppPackageId"
        return
    }
    if ($out) { [Console]::Error.WriteLine($out) }
    Fail "could not install SamXrayTV TV app (use -NoApp to skip)"
}

function Install-Tizen4 {
    param([switch]$Experimental)

    Initialize-PanelPass
    Initialize-ProbeToken
    $script:TizenExe = Resolve-TizenPath $Tizen
    $wgtDir = [System.IO.Path]::Combine($BuildDir, "tizen4", "wgt")
    $tizen4Files = @(
        [System.IO.Path]::Combine($BuildDir, "tv", "samxraytv"),
        [System.IO.Path]::Combine($BuildDir, "tv", "elfloader.js"),
        [System.IO.Path]::Combine($wgtDir, "config.xml"),
        [System.IO.Path]::Combine($wgtDir, "icon.png"),
        [System.IO.Path]::Combine($wgtDir, "index.html"),
        [System.IO.Path]::Combine($wgtDir, "service", "service.js")
    )
    foreach ($path in $tizen4Files) {
        if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
            Fail "missing $path (run scripts/build.sh --tizen4 or unpack a release archive)"
        }
    }

    $geoip = [System.IO.Path]::Combine($BuildDir, "tv", "geoip.dat")
    $geosite = [System.IO.Path]::Combine($BuildDir, "tv", "geosite.dat")
    if (-not (Test-Path -LiteralPath $geoip -PathType Leaf)) {
        Write-Host "    downloading geoip.dat"
        Invoke-Curl @("-fsSL", "-o", $geoip, "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat") | Out-Null
    }
    if (-not (Test-Path -LiteralPath $geosite -PathType Leaf)) {
        Write-Host "    downloading geosite.dat"
        Invoke-Curl @("-fsSL", "-o", $geosite, "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat") | Out-Null
    }
    $geoipGz = "$geoip.gz"
    $geositeGz = "$geosite.gz"
    New-GzipFile $geoip $geoipGz
    New-GzipFile $geosite $geositeGz

    $stage = "/home/owner/share/tmp/sdk_tools"
    $probeDebug = Join-Path $BuildDir ".probe.debug"
    Write-TextLf $probeDebug "1"
    $null = Invoke-Sdb -Arguments @("-s", $script:Serial, "shell", "mkdir -p '$stage'") -AllowFail -Quiet
    Push-TvFile (Join-Path $BuildDir "panel.pass") "$stage/panel.pass"
    Push-TvFile (Join-Path $BuildDir "probe.token") "$stage/.probe.token"
    Push-TvFile $probeDebug "$stage/.probe.debug"

    Initialize-TizenProfile $BuildDir

    $diag = Wait-Tizen4Root 6
    $alreadyRoot = ($diag -and ($diag -match "(?m)^root=true$"))
    if (-not $alreadyRoot) {
        Write-Host "==> probing existing rootprobe4.Service"
        $null = Invoke-Tizen @("run", "-p", "rootprobe4.Service", "-s", "${TvIp}:26101") -AllowFail
        if ($script:LastExitCode -eq 0) {
            $diag = Wait-Tizen4Root 15
            if ($diag -and ($diag -match "(?m)^root=true$")) { $alreadyRoot = $true }
        }
    }
    if ($alreadyRoot) {
        Write-Host "==> rootprobe4 already running as root (skipping install)"
    } else {
        foreach ($stale in @("rootprobe4.wgt", "signature1.xml", "author-signature.xml", ".manifest.tmp")) {
            Remove-Item -LiteralPath ([System.IO.Path]::Combine($wgtDir, $stale)) -Force -ErrorAction SilentlyContinue
        }
        Write-Host "==> packaging rootprobe4.wgt (profile: $TizenProfile)"
        Push-Location $wgtDir
        try {
            $out = Invoke-Tizen @("package", "-t", "wgt", "-s", $TizenProfile, "--", $wgtDir)
        } finally {
            Pop-Location
        }
        if (-not (Test-Path -LiteralPath ([System.IO.Path]::Combine($wgtDir, "rootprobe4.wgt")) -PathType Leaf)) {
            if ($out) { [Console]::Error.WriteLine($out) }
            Fail "rootprobe4.wgt was not produced"
        }

        Write-Host "==> installing rootprobe4 on $TvIp"
        Push-Location $wgtDir
        try {
            $installOut = Invoke-Tizen @("install", "-n", "rootprobe4.wgt", "-s", "${TvIp}:26101") -AllowFail
        } finally {
            Pop-Location
        }
        if ($script:LastExitCode -ne 0 -or $installOut -notmatch "install completed") {
            Write-Host "    install did not complete (already-installed package?); trying to start existing rootprobe4.Service"
            $installErr = $installOut
            $runOut = Invoke-Tizen @("run", "-p", "rootprobe4.Service", "-s", "${TvIp}:26101") -AllowFail
            $diag = Wait-Tizen4Root 30
            if (-not $diag) {
                if ($installErr) { [Console]::Error.WriteLine($installErr) }
                if ($runOut) { [Console]::Error.WriteLine($runOut) }
                Fail "rootprobe4 could not be installed or started (storage full? signing mismatch?)"
            }
        } else {
            Write-Host "==> starting rootprobe4.Service"
            $null = Invoke-Tizen @("run", "-p", "rootprobe4.Service", "-s", "${TvIp}:26101")
        }
        if (-not $diag) {
            Write-Host "==> waiting for root shell on :18734"
            $diag = Wait-Tizen4Root 30
        }
        if (-not $diag) {
            $d = Invoke-CurlCapture @("-fsS", "--noproxy", "*", "-m", "3", "-H", "X-Rootprobe-Token: $($script:ProbeToken)", "http://${TvIp}:18734/diag")
            if ($d.Code -eq 0 -and $d.Output) { [Console]::Error.WriteLine($d.Output) }
            if ($Experimental) {
                [Console]::Error.WriteLine("Tizen 5.x probe did not reach uid 0; see the research routes printed by --help/README.")
            }
            Fail "rootprobe4 service did not reach root=true"
        }
        Write-Host (($diag -split "`n")[0..1] -join "`n")
    }

    Write-Host "==> pushing runtime files to sdk_tools"
    Push-TvFile ([System.IO.Path]::Combine($BuildDir, "tv", "samxraytv")) "$stage/samxraytv"
    Push-TvFile ([System.IO.Path]::Combine($BuildDir, "tv", "elfloader.js")) "$stage/elfloader.js"
    Push-TvFile ([System.IO.Path]::Combine($BuildDir, "tv", "samxray-service.js")) "$stage/samxray-service.js"
    Push-TvFile ([System.IO.Path]::Combine($BuildDir, "tv", "samxraytv.service")) "$stage/samxraytv.service"
    Push-TvFile $geoipGz "$stage/geoip.dat.gz"
    Push-TvFile $geositeGz "$stage/geosite.dat.gz"

    Write-Host "==> moving files into $AppDir"
    Invoke-Tv4Exec ("mkdir -p '$AppDir' '$UnitDir/default.target.wants' && " +
        "mv -f '$stage/samxraytv' '$AppDir/samxraytv' && " +
        "mv -f '$stage/elfloader.js' '$AppDir/elfloader.js' && " +
        "mv -f '$stage/geoip.dat.gz' '$AppDir/geoip.dat.gz' && " +
        "mv -f '$stage/geosite.dat.gz' '$AppDir/geosite.dat.gz' && " +
        "mv -f '$stage/samxray-service.js' '$AppDir/samxray-service.js' && " +
        "mv -f '$stage/samxraytv.service' '$UnitDir/samxraytv.service' && " +
        "mv -f '$stage/panel.pass' '$AppDir/panel.pass' && " +
        "mv -f '$stage/.probe.token' '$AppDir/probe.token'")
    Invoke-Tv4Exec ("chmod 755 '$AppDir/samxraytv' && " +
        "chmod 600 '$AppDir/panel.pass' '$AppDir/probe.token' && " +
        "chmod 644 '$AppDir/elfloader.js' '$AppDir/samxray-service.js' '$AppDir/geoip.dat.gz' '$AppDir/geosite.dat.gz' '$UnitDir/samxraytv.service' && " +
        "ln -sf '$UnitDir/samxraytv.service' '$UnitDir/default.target.wants/samxraytv.service' && " +
        "chown -R 5001:100 '$UnitDir'")
    Invoke-Tv4Exec "export XDG_RUNTIME_DIR=/run/user/5001 DBUS_SESSION_BUS_ADDRESS='kernel:path=/sys/fs/kdbus/5001-user/bus'; systemctl --user daemon-reload >/dev/null 2>&1 || true"
    # Restart the app so the freshly pushed binary (with /healthz and panel auth)
    # runs. A legacy service.js only polls /api/status and cannot talk to the
    # auth-gated binary, so bounce the user unit and let systemd start the new
    # samxray-service.js from $AppDir.
    if ($script:Tv4ApiV2) {
        Invoke-Tv4Exec "test -f '$AppDir/app.pid' && kill `$(cat '$AppDir/app.pid') 2>/dev/null || true"
    } else {
        Write-Host "    legacy rootprobe service detected: restarting user unit with hardened service.js"
        $restartFile = Join-Path $BuildDir ".restart-legacy.sh"
        $restartText = @"
test -f '$AppDir/app.pid' && kill `$(cat '$AppDir/app.pid') 2>/dev/null || true
for p in /proc/[0-9]*; do
  pid=`${p#/proc/}
  c=`$(tr '\0' ' ' < "`$p/cmdline" 2>/dev/null)
  case "`$c" in
    '/usr/bin/node '*samxray-service.js*) kill -9 "`$pid" 2>/dev/null || true ;;
  esac
done
"@
        Write-TextLf $restartFile $restartText
        Push-TvFile $restartFile "$stage/.restart-legacy.sh"
        # Killing the legacy node drops this /exec reply; ignore it and wait
        # for systemd Restart=always to bring up the new token-gated service.
        $null = Invoke-CurlCapture @("-fsS", "--noproxy", "*", "-m", "5", "-H", "X-Rootprobe-Token: $($script:ProbeToken)", "-G", "--data-urlencode", "cmd=. $stage/.restart-legacy.sh", "http://${TvIp}:18734/exec")
        $script:Tv4ApiV2 = $false
        $diag = $null
        for ($i = 0; $i -lt 40; $i++) {
            $d = Wait-Tizen4Root 1
            if ($d -and $script:Tv4ApiV2) { $diag = $d; break }
            Start-Sleep -Seconds 1
        }
        if (-not $diag) { Fail "hardened service did not come up after legacy restart" }
    }
    Write-Host "==> cold-boot unit installed: $UnitDir/samxraytv.service"

    Write-Host "==> waiting for web panel http://${TvIp}:18080"
    for ($i = 0; $i -lt 45; $i++) {
        Start-Sleep -Seconds 2
        $status = Invoke-CurlCapture @("-fsS", "--noproxy", "*", "-m", "4", "http://${TvIp}:18080/healthz")
        if ($status.Code -eq 0) {
            if ($EnableDebugShell -or $env:ROOTPROBE_DEBUG_SHELL -eq "1") {
                Invoke-Tv4Exec "printf '1' > '$AppDir/probe.debug' && chmod 600 '$AppDir/probe.debug' && rm -f '$stage/.probe.debug' '$stage/.probe.token'"
                Write-Host "    root console :18734 stays enabled (token in $(Join-Path $BuildDir 'probe.token'))"
            } else {
                Invoke-Tv4Exec "rm -f '$AppDir/probe.debug' '$stage/.probe.debug' '$stage/.probe.token'"
            }
            Write-Host "==> panel OK"
            Install-TvApp
            Write-Host "==> installed. open http://${TvIp}:18080 and sign in with the panel password."
            return
        }
    }
    Fail "panel did not answer; check /tmp/rootprobe-service.log, $AppDir/daemon.out and $AppDir/app.log on the TV"
}

function Install-Tizen6 {
    Initialize-PanelPass
    Initialize-Signing $BuildDir

    $required = @(
        [System.IO.Path]::Combine($BuildDir, "tv", "samxraytv"),
        [System.IO.Path]::Combine($BuildDir, "tv", "goloader.dll"),
        [System.IO.Path]::Combine($BuildDir, "aroot", "pkg.tar.gz"),
        [System.IO.Path]::Combine($BuildDir, "aroot", "pkg.tar.gz.signature"),
        [System.IO.Path]::Combine($BuildDir, "aroot", "public.pem")
    )
    foreach ($path in $required) {
        if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
            Fail "missing $path (unpack a release archive or build first)"
        }
    }

    Write-Host "==> preparing TV directories"
Invoke-TvSh "mkdir -p '$AppDir' '$AppDir/aroot' '$UnitDir/default.target.wants' /home/owner/share/tmp/sdk_tools"

Write-Host "==> pushing runtime files"
$tvFiles = @(
    "samxraytv",
    "goloader.dll",
    "goloader.runtimeconfig.json",
    "samxraytv-boot.dll",
    "samxraytv-boot.runtimeconfig.json",
    "ads_hosts",
    "watchdog.sh"
)
if ($EnableSdbProxy) {
    $tvFiles += @("samxraytv-proxy.dll", "samxraytv-proxy.runtimeconfig.json")
}
foreach ($name in $tvFiles) {
    Push-TvFile ([System.IO.Path]::Combine($BuildDir, "tv", $name)) "$AppDir/$name"
}
Push-TvFile (Join-Path $BuildDir "panel.pass") "$AppDir/panel.pass"

$arootFiles = @(
    "pkg.tar.gz",
    "pkg.tar.gz.signature",
    "public.pem",
    "passwd",
    "SamsungTvArchiveRoot.dll",
    "SamsungTvArchiveRoot.runtimeconfig.json",
    "sdb_launch.sh"
)
foreach ($name in $arootFiles) {
    $local = [System.IO.Path]::Combine($BuildDir, "aroot", $name)
    if (-not (Test-Path -LiteralPath $local -PathType Leaf)) {
        if ($name -in @("pkg.tar.gz", "pkg.tar.gz.signature", "public.pem")) {
            Fail "missing $local"
        }
        continue
    }
    Push-TvFile $local "$AppDir/aroot/$name"
}

Write-Host "==> geo assets"
$geoip = [System.IO.Path]::Combine($BuildDir, "tv", "geoip.dat")
$geosite = [System.IO.Path]::Combine($BuildDir, "tv", "geosite.dat")
if (-not (Test-Path -LiteralPath $geoip -PathType Leaf)) {
    Write-Host "    downloading geoip.dat"
    Invoke-Curl @("-fsSL", "-o", $geoip, "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat") | Out-Null
}
if (-not (Test-Path -LiteralPath $geosite -PathType Leaf)) {
    Write-Host "    downloading geosite.dat"
    Invoke-Curl @("-fsSL", "-o", $geosite, "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat") | Out-Null
}
Push-TvFile $geoip "$AppDir/geoip.dat"
Push-TvFile $geosite "$AppDir/geosite.dat"

Write-Host "==> systemd user units"
$bootUnit = @"
[Unit]
Description=SamXrayTV boot hook
After=basic.target

[Service]
Type=oneshot
ExecStart=/usr/bin/dotnet $AppDir/samxraytv-boot.dll $TvIp

[Install]
WantedBy=default.target
"@
$bootUnitPath = Join-Path $BuildDir "samxraytv-boot.service"
Write-TextLf $bootUnitPath $bootUnit
Push-TvFile $bootUnitPath "$UnitDir/samxraytv-boot.service"
Invoke-TvSh ("chmod 755 '$AppDir/samxraytv' '$AppDir/watchdog.sh' '$AppDir/aroot/sdb_launch.sh' && " +
    "chmod 600 '$AppDir/panel.pass' && " +
    "chmod 644 '$UnitDir/samxraytv-boot.service' && " +
    "ln -sf '$UnitDir/samxraytv-boot.service' '$UnitDir/default.target.wants/samxraytv-boot.service'")

if ($EnableSdbProxy) {
$proxyUnit = @"
[Unit]
Description=SamXrayTV SDB proxy 26102 to 26101
After=samxraytv-boot.service

[Service]
Type=simple
ExecStart=/usr/bin/dotnet $AppDir/samxraytv-proxy.dll $TvIp
Restart=always
RestartSec=1

[Install]
WantedBy=default.target
"@
$proxyUnitPath = Join-Path $BuildDir "samxraytv-proxy.service"
Write-TextLf $proxyUnitPath $proxyUnit
Push-TvFile $proxyUnitPath "$UnitDir/samxraytv-proxy.service"
Invoke-TvSh ("chmod 644 '$UnitDir/samxraytv-proxy.service' && " +
    "ln -sf '$UnitDir/samxraytv-proxy.service' '$UnitDir/default.target.wants/samxraytv-proxy.service'")
}

Write-Host "==> starting root hook (archive-root package)"
Invoke-TvSh ". '$AppDir/aroot/sdb_launch.sh'"

Write-Host "==> waiting for web panel http://${TvIp}:18080"
$ok = $false
for ($i = 0; $i -lt 30; $i++) {
    Start-Sleep -Seconds 2
    $code = Invoke-Curl @("-fsS", "--noproxy", "*", "-m", "4", "http://${TvIp}:18080/healthz") -AllowFail
    if ($code -eq 0) { $ok = $true; break }
}
if (-not $ok) {
    Fail "panel did not answer; check $AppDir/rootboot.log, watchdog.log, app.log on the TV"
}
if (-not $EnableSdbProxy) {
$disableProxy = @'
rm -f '/opt/usr/home/owner/.config/systemd/user/samxraytv-proxy.service' '/opt/usr/home/owner/.config/systemd/user/default.target.wants/samxraytv-proxy.service'
for p in /proc/[0-9]*; do
  [ -d "$p" ] || continue
  c=$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null) || continue
  case "$c" in
    *samxraytv-proxy.dll*) kill "${p#/proc/}" 2>/dev/null || true ;;
  esac
done
'@
    Invoke-TvSh $disableProxy
}
Write-Host "==> panel OK"
Install-TvApp
Write-Host "==> installed. open http://${TvIp}:18080 and sign in with the panel password."
}

if (-not (Test-Path -LiteralPath $BuildDir -PathType Container)) {
    Fail "build directory not found: $BuildDir (unpack a release archive first)"
}
$BuildDir = (Resolve-Path -LiteralPath $BuildDir).Path
$script:CurlExe = Resolve-CurlExe
$script:SdbExe = Resolve-SdbPath $Sdb

$script:Serial = Connect-Tv $TvIp
Write-Host "==> sdb $($script:Serial)"

# Version gate: nothing is built, signed or pushed before this branch.
$capability = Get-SdbOutput @("-s", $script:Serial, "capability")
$versionMatch = [regex]::Match($capability, "(?m)^platform_version:\s*([^\n]+)")
if (-not $versionMatch.Success) {
    Fail "could not read platform_version from sdb capability"
}
$Platform = $versionMatch.Groups[1].Value.Trim()
$platformParts = $Platform -split "\."
$platformMajor = 0
if (-not [int]::TryParse($platformParts[0], [ref]$platformMajor)) {
    Fail "unexpected Tizen version '$Platform'"
}
Write-Host "==> Tizen $Platform"

if ($platformMajor -eq 4) {
    Install-Tizen4
} elseif ($platformMajor -eq 5) {
    if ($TryTizen5) {
        Write-Host "==> Tizen 5.x: experimental probe (persistent root is not guaranteed)"
        Install-Tizen4 -Experimental
    } else {
        Write-Tizen5Guide
        exit 3
    }
} elseif ($platformMajor -ge 6) {
    Install-Tizen6
} else {
    Fail "unsupported Tizen $Platform (supported: 4.x, 5.x experimental, 6.0+)"
}
