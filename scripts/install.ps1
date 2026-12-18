[CmdletBinding(DefaultParameterSetName='Release')]
param(
    [Parameter(ParameterSetName='Source')][switch]$FromSource,
    [Parameter(ParameterSetName='Archives',Mandatory=$true)][string]$ArchiveDirectory,
    [switch]$CheckOnly
)

$ErrorActionPreference = 'Stop'
$Version = '0.1.0'
$BaseUrl = "https://github.com/fallingnight131/dev-mgmt-codex/releases/download/v$Version"
$null = Get-Command git -CommandType Application -ErrorAction Stop
$null = Get-Command codex -CommandType Application -ErrorAction Stop
$Architecture = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64' { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw 'Unsupported Windows architecture.' }
}
$Name = "dev-mgmt_${Version}_windows_${Architecture}.zip"
$Temp = Join-Path ([System.IO.Path]::GetTempPath()) ('dev-mgmt-' + [Guid]::NewGuid().ToString('N'))
$null = New-Item -Path $Temp -ItemType Directory
$Binary = Join-Path $Temp 'dev-mgmt.exe'
$ZipFile = Join-Path $Temp $Name
$Checksums = Join-Path $Temp 'SHA256SUMS'
try {
    if ($FromSource) {
        $OldCGO = $env:CGO_ENABLED
        $OldWork = $env:GOWORK
        Push-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)
        try {
            $env:CGO_ENABLED = '0'
            $env:GOWORK = 'off'
            go build -mod=readonly -buildvcs=false -trimpath -o $Binary .
            if ($LASTEXITCODE -ne 0) { throw 'Go build failed.' }
        } finally {
            $env:CGO_ENABLED = $OldCGO
            $env:GOWORK = $OldWork
            Pop-Location
        }
    } else {
        if ($ArchiveDirectory) {
            Copy-Item -LiteralPath (Join-Path $ArchiveDirectory $Name) -Destination $ZipFile
            Copy-Item -LiteralPath (Join-Path $ArchiveDirectory 'SHA256SUMS') -Destination $Checksums
        } else {
            Invoke-WebRequest -Uri "$BaseUrl/SHA256SUMS" -OutFile $Checksums -UseBasicParsing
            Invoke-WebRequest -Uri "$BaseUrl/$Name" -OutFile $ZipFile -UseBasicParsing
        }
        $Pattern = '^([a-fA-F0-9]{64})  ' + [Regex]::Escape($Name) + '$'
        $Expected = @(Get-Content -LiteralPath $Checksums | ForEach-Object {
            if ($_ -match $Pattern) { $Matches[1] }
        })
        if ($Expected.Count -ne 1 -or (Get-FileHash -LiteralPath $ZipFile -Algorithm SHA256).Hash -ne $Expected[0]) {
            throw 'SHA-256 mismatch.'
        }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $Archive = [System.IO.Compression.ZipFile]::OpenRead($ZipFile)
        try {
            $Entry = @($Archive.Entries | Where-Object { $_.FullName -ceq 'dev-mgmt.exe' })
            if ($Entry.Count -ne 1) { throw 'Unexpected ZIP contents.' }
            [System.IO.Compression.ZipFileExtensions]::ExtractToFile($Entry[0], $Binary)
        } finally {
            $Archive.Dispose()
        }
    }
    $Payload = @{confirm = (-not $CheckOnly.IsPresent)} | ConvertTo-Json -Compress
    $Payload | & $Binary install --input -
    if ($LASTEXITCODE -ne 0) { throw 'dev-mgmt installation failed.' }
} finally {
    foreach ($Item in @($Binary, $ZipFile, $Checksums)) {
        if (Test-Path -LiteralPath $Item -PathType Leaf) { Remove-Item -LiteralPath $Item -Force }
    }
    [System.IO.Directory]::Delete($Temp, $false)
}
