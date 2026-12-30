# Install from GitHub releases with Windows PowerShell 5.1 or PowerShell 7.
# Set SERVER=1 for the server. VERSION, GITHUB_URL and INSTALL_DIR work as in install.sh.
# Set NO_MODIFY_PATH=1 to leave both the user and session PATH unchanged.
# Keep variables and preferences local even when piped to Invoke-Expression.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $homeURL = 'https://github.com/yanang007/gobuildd'
    $repo = $homeURL
    if ($env:GITHUB_URL) { $repo = $env:GITHUB_URL.TrimEnd('/') }

    switch ([string]$env:SERVER) {
        '1' { $bin = 'gobuildd-server' }
        '0' { $bin = 'gobuildd' }
        ''  { $bin = 'gobuildd' }
        default { throw 'SERVER must be 0, 1 or unset' }
    }
    $arch = $env:PROCESSOR_ARCHITEW6432
    if (!$arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    if ($arch -notin 'AMD64', 'ARM64') { throw "Unsupported Windows architecture: $arch" }
    $arch = $arch.ToLowerInvariant()

    $version = $env:VERSION
    if (!$version -or $version -eq 'latest') {
        $head = Invoke-WebRequest -UseBasicParsing -Method Head -Uri "$repo/releases/latest"
        # Windows PowerShell uses HttpWebResponse, PowerShell 7 uses HttpResponseMessage.
        if ($PSVersionTable.PSVersion.Major -eq 5) {
            $uri = $head.BaseResponse.ResponseUri
        } else {
            $uri = $head.BaseResponse.RequestMessage.RequestUri
        }
        $version = $uri.Segments[-1]
        if ($version -notlike 'v*') { throw 'Could not determine latest release. Set VERSION.' }
    }
    $version = $version -replace '^v', ''
    if ($version -notmatch '^\d+\.\d+\.\d+([-+][\w.+-]+)?$') { throw "Invalid version: $version" }
    $archive = "${bin}_${version}_windows_$arch.zip"
    $base = "$repo/releases/download/v$version"
    $defaultBin = 'Programs\gobuildd\bin'
    $dir = $env:INSTALL_DIR
    if (!$dir) { $dir = Join-Path $env:LOCALAPPDATA $defaultBin }
    $dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($dir)
    $exe = Join-Path $dir "$bin.exe"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ([IO.Path]::GetRandomFileName())
    [void][IO.Directory]::CreateDirectory($tmp)
    try {
        Write-Output "Downloading $bin v$version for windows/$arch"
        $zip = Join-Path $tmp $archive
        Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive" -OutFile $zip
        $checksums = Join-Path $tmp 'checksums.txt'
        Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt" -OutFile $checksums
        $pattern = '^([a-fA-F0-9]{64})\s+\*?' + [regex]::Escape($archive) + '$'
        $entries = @(Select-String -LiteralPath $checksums -Pattern $pattern -CaseSensitive)
        if ($entries.Count -ne 1) { throw "Expected one checksum for $archive in checksums.txt" }
        if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne $entries[0].Matches[0].Groups[1].Value) {
            throw "Checksum mismatch for $archive"
        }

        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $package = [IO.Compression.ZipFile]::OpenRead($zip)
        try {
            $entry = $package.GetEntry("$bin.exe")
            if (!$entry) { throw "Missing $bin.exe in $archive" }
            [void][IO.Directory]::CreateDirectory($dir)
            [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $exe, $true)
        } finally {
            $package.Dispose()
        }
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force
    }

    function Add-PathEntry([string]$PathValue, [string]$Directory) {
        foreach ($part in $PathValue.Split(';')) {
            $expanded = [Environment]::ExpandEnvironmentVariables($part)
            if ($expanded.Trim().Trim('"').TrimEnd('\') -eq $Directory.TrimEnd('\')) {
                return $PathValue
            }
        }
        if (!$PathValue) { return $Directory }
        return $PathValue.TrimEnd(';') + ';' + $Directory
    }

    $sessionPath = Add-PathEntry $env:Path $dir
    if ($env:INSTALL_DIR -or $env:NO_MODIFY_PATH -eq '1') {
        if ($sessionPath -ne $env:Path) { Write-Output "To run by name, add this directory to PATH: $dir" }
    } else {
        # Preserve expandable entries such as %JAVA_HOME%\bin and their registry type.
        $key = Get-Item -LiteralPath 'HKCU:\Environment'
        $userPath = $key.GetValue('Path', $null, 'DoNotExpandEnvironmentNames')
        $updated = Add-PathEntry $userPath $dir
        if ($updated -ne $userPath) {
            $kind = if ($null -eq $userPath) { 'ExpandString' } else { $key.GetValueKind('Path') }
            Set-ItemProperty -LiteralPath 'HKCU:\Environment' -Name Path -Value $updated -Type $kind

            # Notify Explorer so new terminals inherit the updated user PATH.
            if (!('GoBuildd.EnvironmentChange' -as [type])) {
                Add-Type -Namespace GoBuildd -Name EnvironmentChange -MemberDefinition @'
[System.Runtime.InteropServices.DllImport("user32.dll", CharSet = System.Runtime.InteropServices.CharSet.Unicode)]
public static extern System.IntPtr SendMessageTimeout(System.IntPtr hwnd, uint msg,
    System.IntPtr wParam, string lParam, uint flags, uint timeout, System.IntPtr result);
'@
            }
            [void][GoBuildd.EnvironmentChange]::SendMessageTimeout(0xffff, 0x1a, 0, 'Environment', 2, 1000, 0)
        }
        $env:Path = $sessionPath
    }

    Write-Output "Installed $exe (v$version)"
    if ($bin -eq 'gobuildd') {
        $flags = '-trimpath'
        $release = [version]($version -split '[-+]')[0]
        if ($release -ge [version]'0.12.0' -and $version -notlike '0.12.0-*') {
            $mock = Join-Path $dir 'gobuildd-mock'
            [void][IO.Directory]::CreateDirectory($mock)
            $wrapper = Join-Path $mock 'compile.exe'
            [IO.File]::Copy($exe, $wrapper, $true)
            Write-Output "Installed $wrapper (v$version)"

            # Go splits GOFLAGS once and the -toolexec value a second time.
            # A path with both spaces and apostrophes needs its short name.
            if ($wrapper -match '\s' -and $wrapper.Contains("'")) {
                try {
                    $fs = New-Object -ComObject Scripting.FileSystemObject
                    $short = $fs.GetFolder($mock).ShortPath
                    if ($short) { $wrapper = Join-Path $short 'compile.exe' }
                } catch {
                    # Short names are optional. Explain the path restriction below.
                }
            }
            if ($wrapper -notmatch '\s') {
                $flags += " -toolexec=$wrapper"
            } elseif (!$wrapper.Contains("'")) {
                $flags += " '-toolexec=""$wrapper""'"
            } else {
                Write-Output 'For -toolexec, choose a path without a combination of spaces and apostrophes.'
            }
        } else {
            Write-Output 'The compile.exe wrapper requires gobuildd v0.12.0 or newer.'
        }

        Write-Output 'Configure Go in this PowerShell session:'
        $client = Get-Command gobuildd -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($client -and $client.Path -eq $exe) {
            Write-Output '$env:GOCACHEPROG="gobuildd prog"'
        } else {
            Write-Output ('$env:GOCACHEPROG = ''"{0}" prog''' -f $exe.Replace("'", "''"))
        }
        # Expand LOCALAPPDATA when the user runs the command. Keep custom and short paths literal.
        if (!$env:INSTALL_DIR -and $flags.Contains($dir)) {
            $flags = $flags.Replace($dir, '$env:LOCALAPPDATA\' + $defaultBin)
            Write-Output ('$env:GOFLAGS="{0}"' -f $flags.Replace('"', '`"'))
        } else {
            Write-Output ('$env:GOFLAGS = ''{0}''' -f $flags.Replace("'", "''"))
        }
    }
    Write-Output "More configuration: $homeURL"
}
