# Builds <Out>\CloudFerry-Setup-<Version>.exe (spec #13). Run on 64-bit Windows
# with PowerShell 7, Go and Git for Windows, after the app's pages were built into
# app\frontend\dist (on Linux: npm ci && npm run build; that does not work on
# Windows yet). Everything it downloads is pinned and checked. Used by
# .github/workflows/windows-installer.yml.
param(
    [Parameter(Mandatory)][string]$Version, # 1.2.0 or 1.2.0-rc1, without "v"
    [string]$Out = 'dist\windows',
    [switch]$InstallTest # the "old version" of the install test; never released
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow

$wailsVersion = 'v3.1.0' # keep equal to WAILS_VERSION in the Makefile
$innoVersion = '6.7.4'
$innoSHA256 = 'a549929319f9120716677c685535ca4671e4b937b5fdc87e2585f32d8eb30e8c'

if ($Version -notmatch '^(\d+\.\d+\.\d+)(-rc\d+)?$') { throw "not a release version: $Version" }
$numbers = $Matches[1]
$root = (Resolve-Path "$PSScriptRoot\..\..").Path
Set-Location $root
$work = "$root\dist\windows-build"
if (Test-Path $work) { Remove-Item -Recurse -Force $work }
$files = (New-Item -ItemType Directory -Force "$work\files").FullName
$outDir = (New-Item -ItemType Directory -Force $Out).FullName

if (-not (Test-Path app\frontend\dist\index.html)) { throw 'app\frontend\dist is missing: build the pages first' }

go install -C app -tags purego "github.com/wailsapp/wails/v3/cmd/wails3@$wailsVersion"
$wails3 = Join-Path (go env GOPATH) 'bin\wails3.exe'

# Icon, manifest and version of a program, as a .syso file that "go build" links.
function New-Resource([string]$dir, [string]$exe) {
    $info = (Get-Content -Raw "$root\app\build\windows\info.json").
        Replace('"ProductVersion": "@VERSION@"', "`"ProductVersion`": `"$Version`"").
        Replace('@VERSION@', $numbers).
        Replace('cloudferry-app.exe', $exe)
    Set-Content -Path "$work\info.json" -Value $info
    & $wails3 generate syso -arch amd64 -icon "$root\app\build\windows\icon.ico" `
        -manifest "$root\app\build\windows\app.manifest" -info "$work\info.json" -out "$root\$dir\rsrc_windows_amd64.syso"
}

$env:CGO_ENABLED = '0'
$tags = if ($InstallTest) { 'production,installtest' } else { 'production' }
New-Resource 'app' 'cloudferry-app.exe'
New-Resource 'cmd\cloudferry' 'cloudferry.exe'
try {
    go build -C app -tags $tags -trimpath -ldflags '-s -w -H windowsgui' -o "$files\cloudferry-app.exe" .
    go build -trimpath -ldflags "-s -w -X main.version=v$Version" -o "$files\cloudferry.exe" ./cmd/cloudferry
}
finally {
    Remove-Item "$root\app\rsrc_windows_amd64.syso", "$root\cmd\cloudferry\rsrc_windows_amd64.syso"
}

# rclone: the same pin and SHA256SUMS check as Linux. Git's bash, not WSL's.
$bash = Join-Path (Split-Path (Split-Path (Get-Command git).Source)) 'bin\bash.exe'
& $bash packaging/fetch-rclone.sh "$env:CF_RCLONE_PIN" windows
Copy-Item dist\rclone\rclone.exe "$files\rclone.exe"
Copy-Item dist\rclone\COPYING "$files\rclone-COPYING.txt"
Copy-Item LICENSE "$files\LICENSE.txt"
Copy-Item packaging\rpm\THIRD-PARTY-LICENSES.md "$files\THIRD-PARTY-LICENSES.md"

# Microsoft changes the bytes of the WebView2 bootstrapper, so it is checked by
# its signature.
$webview2 = "$files\MicrosoftEdgeWebview2Setup.exe"
Invoke-WebRequest 'https://go.microsoft.com/fwlink/p/?LinkId=2124703' -OutFile $webview2
$signature = Get-AuthenticodeSignature $webview2
$publisher = $signature.SignerCertificate.GetNameInfo('SimpleName', $false)
if ($signature.Status -ne 'Valid' -or $publisher -ne 'Microsoft Corporation') {
    throw "the WebView2 bootstrapper is not signed by Microsoft: $($signature.Status), $publisher"
}

$inno = "$work\innosetup-$innoVersion.exe"
$tag = 'is-' + $innoVersion.Replace('.', '_')
Invoke-WebRequest "https://github.com/jrsoftware/issrc/releases/download/$tag/innosetup-$innoVersion.exe" -OutFile $inno
if ((Get-FileHash $inno -Algorithm SHA256).Hash -ne $innoSHA256) { throw "Inno Setup ${innoVersion}: checksum does not match" }
$setup = Start-Process $inno -Wait -PassThru -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/CURRENTUSER', "/DIR=`"$work\inno`""
if ($setup.ExitCode -ne 0) { throw "Inno Setup ${innoVersion}: install failed with $($setup.ExitCode)" }

& "$work\inno\ISCC.exe" /Qp "/DAppVersion=$Version" "/DFileVersion=$numbers" "/DSource=$files" "/DRoot=$root" "/O$outDir" "$PSScriptRoot\cloudferry.iss"

$built = Get-Item "$outDir\CloudFerry-Setup-$Version.exe"
Write-Host ('{0}: {1:N1} MB' -f $built.Name, ($built.Length / 1MB))
