# handcar installer for Windows: downloads the latest release, checks its
# checksum, and puts handcar.exe on your PATH. It needs no admin rights, asks
# nothing and uses no package manager.
#
#   irm https://raw.githubusercontent.com/livetemplate/handcar/main/install.ps1 | iex
#
# Settings (environment variables):
#   HANDCAR_VERSION      install this tag (for example v0.46.1), not the latest
#   HANDCAR_INSTALL_DIR  install into this folder, not %LOCALAPPDATA%\Programs\handcar
#   HANDCAR_BASE_URL     download the archive and checksums.txt from this URL
#                        or local folder (a mirror), not the GitHub release
#
# It writes two places only: the install folder, and your own PATH (not the
# machine's). A run from a prompt to a pull request needs git; a review of a
# folder of documents does not. Uninstall later with `handcar --uninstall`.

$ErrorActionPreference = 'Stop'

function Get-HandcarFile([string]$Base, [string]$Name, [string]$Dest) {
    if (Test-Path -LiteralPath $Base -PathType Container) {
        Copy-Item -LiteralPath (Join-Path $Base $Name) -Destination $Dest
        return
    }
    # The progress bar makes Windows PowerShell 5 downloads many times slower.
    $saved = $ProgressPreference
    $ProgressPreference = 'SilentlyContinue'
    try {
        Invoke-WebRequest -Uri "$Base/$Name" -OutFile $Dest -UseBasicParsing
    } finally {
        $ProgressPreference = $saved
    }
}

function Install-Handcar {
    $owner = 'livetemplate'
    $repo = 'handcar'
    if (-not [Environment]::Is64BitOperatingSystem) {
        throw 'handcar needs 64-bit Windows.'
    }
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $tag = $env:HANDCAR_VERSION
    if (-not $tag) {
        Write-Host 'Resolving latest release...'
        $tag = (Invoke-RestMethod -Uri "https://api.github.com/repos/$owner/$repo/releases/latest" -UseBasicParsing).tag_name
        if (-not $tag) { throw 'Could not find the latest release tag.' }
    }
    $dir = $env:HANDCAR_INSTALL_DIR
    if (-not $dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\handcar' }
    $base = $env:HANDCAR_BASE_URL
    if (-not $base) { $base = "https://github.com/$owner/$repo/releases/download/$tag" }
    $base = $base.TrimEnd('/')

    # Releases are built for amd64 only; Windows on arm64 runs that build.
    $archive = "handcar_$($tag.TrimStart('v'))_windows_amd64.zip"
    Write-Host "Installing handcar $tag..."

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("handcar-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Get-HandcarFile $base $archive (Join-Path $tmp $archive)
        Get-HandcarFile $base 'checksums.txt' (Join-Path $tmp 'checksums.txt')

        # checksums.txt lists "<sha256>  <archive name>" per line.
        $want = $null
        foreach ($line in Get-Content -LiteralPath (Join-Path $tmp 'checksums.txt')) {
            $parts = $line -split '\s+', 2
            if ($parts.Count -eq 2 -and $parts[1].Trim() -eq $archive) { $want = $parts[0] }
        }
        if (-not $want) { throw "No checksum for $archive in checksums.txt." }
        $got = (Get-FileHash -LiteralPath (Join-Path $tmp $archive) -Algorithm SHA256).Hash
        if ($got -ne $want) {
            throw "Checksum mismatch for $archive (expected $want, got $got). Nothing was installed."
        }

        Expand-Archive -LiteralPath (Join-Path $tmp $archive) -DestinationPath (Join-Path $tmp 'x') -Force
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
        Copy-Item -LiteralPath (Join-Path $tmp 'x\handcar.exe') -Destination (Join-Path $dir 'handcar.exe') -Force
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }
    Write-Host "Installed handcar $tag to $dir\handcar.exe"

    # The user's own PATH, so new terminals and agents find it. This session's
    # PATH too, so the next command here does.
    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (-not $userPath) { $userPath = '' }
    if (($userPath -split ';') -notcontains $dir) {
        [Environment]::SetEnvironmentVariable('Path', (($userPath.TrimEnd(';') + ';' + $dir).TrimStart(';')), 'User')
        Write-Host "Added $dir to your PATH. Open a new terminal to use it there."
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }

    Write-Host "Run 'handcar --version' to confirm."
}

Install-Handcar
