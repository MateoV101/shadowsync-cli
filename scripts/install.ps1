$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

$Owner = 'MateoV101'
$Repo = 'shadowsync-cli'
$Base = if ($env:SS_RELEASES_URL) { $env:SS_RELEASES_URL.TrimEnd('/') } else { 'https://github.com' }
if ($Base -notmatch '^(https://|http://(localhost|127(\.\d{1,3}){3}|\[::1\])(:\d+)?(/|$))') { throw "SS_RELEASES_URL must be https:// (or http:// to localhost): $Base" }
$Version = if ($env:SS_VERSION) { $env:SS_VERSION.TrimStart('v') } else { '' }
$ArchiveFile = $env:SS_ARCHIVE

for ($i = 0; $i -lt $args.Count; $i++) {
    switch ($args[$i]) {
        '-Version' { $Version = "$($args[$i + 1])".TrimStart('v'); $i++ }
        '-Archive' { $ArchiveFile = $args[$i + 1]; $i++ }
        default { throw "unknown option $($args[$i])" }
    }
}

function Say($m) { Write-Host $m }
function Ok($m) { Write-Host "v $m" -ForegroundColor Green }
function Warn($m) { Write-Host "! $m" -ForegroundColor Yellow }
function IsSS($p) {
    $v = try { "$(& $p --version 2>$null | Select-Object -First 1)" } catch { '' }
    return $v -match '^ss (dev|v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?)$'
}

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "unsupported CPU $($env:PROCESSOR_ARCHITECTURE)" }
}

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("ss-install-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $sums = Join-Path $tmp 'checksums.txt'
    if ($ArchiveFile) {
        if (-not (Test-Path $ArchiveFile)) { throw "$ArchiveFile not found" }
        $besides = Join-Path (Split-Path -Parent (Resolve-Path $ArchiveFile)) 'checksums.txt'
        if (-not (Test-Path $besides)) { throw "checksums.txt must be next to $ArchiveFile" }
        $name = Split-Path -Leaf $ArchiveFile
        Copy-Item $ArchiveFile (Join-Path $tmp $name)
        Copy-Item $besides $sums
    } else {
        $rel = if ($Version) { "$Base/$Owner/$Repo/releases/download/v$Version" } else { "$Base/$Owner/$Repo/releases/latest/download" }
        Invoke-WebRequest -UseBasicParsing -Uri "$rel/checksums.txt" -OutFile $sums
        $suffix = "_windows_$arch.zip"
        $name = (Get-Content $sums | ForEach-Object { ($_ -split '\s+')[1] -replace '^\*', '' } |
            Where-Object { $_ -like 'ss_*' -and $_.EndsWith($suffix) } | Select-Object -First 1)
        if (-not $name) { throw "this release has no ss for windows/$arch" }
        Say "Downloading $name"
        Invoke-WebRequest -UseBasicParsing -Uri "$rel/$name" -OutFile (Join-Path $tmp $name)
    }

    $want = (Get-Content $sums | Where-Object { (($_ -split '\s+')[1] -replace '^\*', '') -eq $name } |
        ForEach-Object { ($_ -split '\s+')[0].ToLower() } | Select-Object -First 1)
    if (-not $want) { throw "$name isn't listed in checksums.txt" }
    $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $name)).Hash.ToLower()
    if ($got -ne $want) { throw "$name doesn't match its checksum: not installing it" }
    Ok 'checksum verified'

    $x = Join-Path $tmp 'x'
    Expand-Archive -Path (Join-Path $tmp $name) -DestinationPath $x
    $new = Get-ChildItem -Path $x -Recurse -Filter 'ss.exe' | Select-Object -First 1
    if (-not $new) { throw "$name has no ss.exe" }
    $newVersion = & $new.FullName --version
    if ($newVersion -notlike 'ss *') { throw "the downloaded ss doesn't run on this machine" }

    $dir = if ($env:SS_INSTALL_DIR) { $env:SS_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\ShadowSync' }
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $target = Join-Path $dir 'ss.exe'
    if ((Test-Path $target) -and -not $env:SS_FORCE) {
        if (-not (IsSS $target)) {
            throw "$target exists and isn't ShadowSync's ss; not replacing it. Set SS_INSTALL_DIR to install elsewhere, or SS_FORCE=1 to replace it"
        }
    }
    if (Test-Path $target) {
        Remove-Item -Force -ErrorAction SilentlyContinue "$target.old"
        Move-Item -Force $target "$target.old"
    }
    Copy-Item $new.FullName $target
    Ok "installed $(& $target --version) at $target"

    $envKey = Get-Item -Path 'HKCU:\Environment'
    $userPath = [string]$envKey.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    $parts = @($userPath -split ';' | Where-Object { $_ })
    $expanded = @($parts | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') })
    if ($expanded -notcontains $dir.TrimEnd('\')) {
        Set-ItemProperty -Path 'HKCU:\Environment' -Name 'Path' -Type ExpandString -Value (($parts + $dir) -join ';')
        [Environment]::SetEnvironmentVariable('SS_INSTALL_PATH_REFRESH', '1', 'User')
        [Environment]::SetEnvironmentVariable('SS_INSTALL_PATH_REFRESH', $null, 'User')
        $env:Path = "$env:Path;$dir"
        Ok "added $dir to your user PATH (open a new terminal to use it)"
    }
    $first = Get-Command ss.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($first -and ($first.Source -ne $target)) {
        if (IsSS $first.Source) {
            Warn "an older ShadowSync ss.exe at $($first.Source) comes before $target on your PATH, so typing ss runs that one. Remove it, or move $dir before it in your PATH (System Properties > Environment Variables)."
        } else {
            Warn "another ss.exe ($($first.Source)) comes before $target on your PATH and isn't ShadowSync's, so typing ss runs that one. Move $dir before it in your PATH (System Properties > Environment Variables), or remove the other one."
        }
        Say "Then open a new terminal and check with: ss --version"
    }

    try { & $target update --finish } catch { Warn "couldn't refresh the Obsidian plugin; ss open does it the next time" }

    $cfg = try { "$(& $target config path 2>$null | Select-Object -First 1)" } catch { '' }
    if (-not $cfg -or -not (Test-Path (Join-Path (Split-Path -Parent $cfg) 'profile.json'))) {
        Say ''
        Say 'Next: ask your ShadowSync admin for a device code, then run'
        Say '    ss login <server> <device code>'
    }
} finally {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $tmp
}
