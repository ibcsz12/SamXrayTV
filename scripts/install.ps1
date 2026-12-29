#requires -Version 5.1
<#
.SYNOPSIS
One-shot installer for a Samsung Tizen TV from Windows (PowerShell 5.1+ / 7+).

.DESCRIPTION
Works with a prebuilt release archive or a local build directory:
  * generates build/keys/private.pem (RSA-2048) with built-in .NET crypto if missing;
  * derives public.pem (SubjectPublicKeyInfo PEM) and signs aroot/pkg.tar.gz (SHA-256, PKCS#1 v1.5);
  * pushes tv/ and aroot/ files over sdb, installs systemd user units, starts the root hook;
  * downloads geoip.dat / geosite.dat with native curl.exe when they are missing.

No OpenSSL and no Go/.NET SDK are required. Native tar.exe (Windows 10 1803+) is only
needed to unpack the release archive itself.

.EXAMPLE
.\scripts\install.ps1 192.168.1.50
.\scripts\install.ps1 192.168.1.50 -Sdb C:\tizen-studio\tools\sdb.exe
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [string]$TvIp,

    [string]$Sdb = "",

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

$script:SdbExe = $null
$script:CurlExe = $null
$script:Serial = $null

function Fail([string]$Message) {
    [Console]::Error.WriteLine("error: $Message")
    exit 1
}

function Write-TextLf([string]$Path, [string]$Text) {
    # TV-side scripts and systemd units must be LF + UTF-8 without BOM.
    $normalized = $Text -replace "`r`n", "`n" -replace "`r", "`n"
    [System.IO.File]::WriteAllText($Path, $normalized, $Utf8NoBom)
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
    Fail "sdb.exe not found. Pass -Sdb <path>, set `$env:SDB, put sdb.exe in the current directory, or install Tizen Studio at C:\tizen-studio."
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

if (-not (Test-Path -LiteralPath $BuildDir -PathType Container)) {
    Fail "build directory not found: $BuildDir (unpack a release archive first)"
}
$BuildDir = (Resolve-Path -LiteralPath $BuildDir).Path
$script:SdbExe = Resolve-SdbPath $Sdb
$script:CurlExe = Resolve-CurlExe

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

$script:Serial = Connect-Tv $TvIp
Write-Host "==> sdb $($script:Serial)"

Write-Host "==> preparing TV directories"
Invoke-TvSh "mkdir -p '$AppDir' '$AppDir/aroot' '$UnitDir/default.target.wants' /home/owner/share/tmp/sdk_tools"

Write-Host "==> pushing runtime files"
$tvFiles = @(
    "samxraytv",
    "goloader.dll",
    "goloader.runtimeconfig.json",
    "samxraytv-boot.dll",
    "samxraytv-boot.runtimeconfig.json",
    "samxraytv-proxy.dll",
    "samxraytv-proxy.runtimeconfig.json",
    "ads_hosts",
    "watchdog.sh"
)
foreach ($name in $tvFiles) {
    Push-TvFile ([System.IO.Path]::Combine($BuildDir, "tv", $name)) "$AppDir/$name"
}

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
$bootUnitPath = Join-Path $BuildDir "samxraytv-boot.service"
$proxyUnitPath = Join-Path $BuildDir "samxraytv-proxy.service"
Write-TextLf $bootUnitPath $bootUnit
Write-TextLf $proxyUnitPath $proxyUnit
Push-TvFile $bootUnitPath "$UnitDir/samxraytv-boot.service"
Push-TvFile $proxyUnitPath "$UnitDir/samxraytv-proxy.service"

Invoke-TvSh ("chmod 755 '$AppDir/samxraytv' '$AppDir/watchdog.sh' '$AppDir/aroot/sdb_launch.sh' && " +
    "chmod 644 '$UnitDir/samxraytv-boot.service' '$UnitDir/samxraytv-proxy.service' && " +
    "ln -sf '$UnitDir/samxraytv-boot.service' '$UnitDir/default.target.wants/samxraytv-boot.service' && " +
    "ln -sf '$UnitDir/samxraytv-proxy.service' '$UnitDir/default.target.wants/samxraytv-proxy.service'")

Write-Host "==> starting root hook (archive-root package)"
Invoke-TvSh ". '$AppDir/aroot/sdb_launch.sh'"

Write-Host "==> waiting for web panel http://${TvIp}:18080"
$ok = $false
for ($i = 0; $i -lt 30; $i++) {
    Start-Sleep -Seconds 2
    $code = Invoke-Curl @("-fsS", "--noproxy", "*", "-m", "4", "http://${TvIp}:18080/api/status") -AllowFail
    if ($code -eq 0) { $ok = $true; break }
}
if (-not $ok) {
    Fail "panel did not answer; check $AppDir/rootboot.log, watchdog.log, app.log on the TV"
}
Invoke-Curl @("-fsS", "--noproxy", "*", "-m", "4", "http://${TvIp}:18080/api/status") | Out-Null
Write-Host ""
Write-Host "==> installed. open http://${TvIp}:18080 to load a subscription URL."
