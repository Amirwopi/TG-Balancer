param(
    [string]$Version = "1.0.0",
    [string]$OutDir = "dist"
)

$ErrorActionPreference = "Stop"

$Commit = "dev"
try {
    $gitCommit = (git rev-parse --short HEAD 2>$null)
    if ($gitCommit) { $Commit = $gitCommit.Trim() }
} catch {}
$BuildDate = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$LdFlags = "-s -w -X main.version=$Version -X main.commit=$Commit -X main.buildDate=$BuildDate"

$Targets = @(
    @{ Name = "linux-amd64";   Bundle = "linux";   GOOS = "linux";   GOARCH = "amd64"; GOARM = "";  Tags = "";           ABI = "";            Ext = "";     Archive = "tar.gz" },
    @{ Name = "linux-arm64";   Bundle = "linux";   GOOS = "linux";   GOARCH = "arm64"; GOARM = "";  Tags = "";           ABI = "";            Ext = "";     Archive = "tar.gz" },
    @{ Name = "linux-armv7";   Bundle = "linux";   GOOS = "linux";   GOARCH = "arm";   GOARM = "7"; Tags = "";           ABI = "";            Ext = "";     Archive = "tar.gz" },
    @{ Name = "android-arm64"; Bundle = "android"; GOOS = "android"; GOARCH = "arm64"; GOARM = "";  Tags = "androidvpn"; ABI = "arm64-v8a";   Ext = "";     Archive = "tar.gz" },
    @{ Name = "android-armv7"; Bundle = "android"; GOOS = "linux";   GOARCH = "arm";   GOARM = "7"; Tags = "androidvpn"; ABI = "armeabi-v7a"; Ext = "";     Archive = "tar.gz" },
    @{ Name = "android-amd64"; Bundle = "android"; GOOS = "linux";   GOARCH = "amd64"; GOARM = "";  Tags = "androidvpn"; ABI = "x86_64";      Ext = "";     Archive = "tar.gz" },
    @{ Name = "windows-amd64"; Bundle = "windows"; GOOS = "windows"; GOARCH = "amd64"; GOARM = "";  Tags = "";           ABI = "";            Ext = ".exe"; Archive = "zip" },
    @{ Name = "windows-arm64"; Bundle = "windows"; GOOS = "windows"; GOARCH = "arm64"; GOARM = "";  Tags = "";           ABI = "";            Ext = ".exe"; Archive = "zip" }
)

if (Test-Path $OutDir) {
    Remove-Item -Recurse -Force $OutDir
}
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

$Checksums = @()

foreach ($t in $Targets) {
    $binName = "tgbalancer-$($t.Name)$($t.Ext)"
    $binPath = Join-Path $OutDir $binName
    $tagNote = if ($t.Tags) { " [tags=$($t.Tags)]" } else { "" }
    Write-Host "Building $binName ($($t.GOOS)/$($t.GOARCH)$(if($t.GOARM){'v'+$t.GOARM})$tagNote)..."

    $env:CGO_ENABLED = "0"
    $env:GOOS = $t.GOOS
    $env:GOARCH = $t.GOARCH
    if ($t.GOARM) {
        $env:GOARM = $t.GOARM
    } else {
        Remove-Item Env:GOARM -ErrorAction SilentlyContinue
    }

    $buildArgs = @("build", "-trimpath")
    if ($t.Tags) {
        $buildArgs += @("-tags", $t.Tags)
    }
    $buildArgs += @("-ldflags", $LdFlags, "-o", $binPath, "./cmd/tgbalancer")

    & go @buildArgs
    if ($LASTEXITCODE -ne 0) {
        throw "Build failed for $($t.Name)"
    }

    # Populate Android APK jniLibs so android/ is immediately ready for Gradle APK packaging.
    if ($t.ABI) {
        $jniDir = Join-Path "android\app\src\main\jniLibs" $t.ABI
        New-Item -ItemType Directory -Force -Path $jniDir | Out-Null
        Copy-Item $binPath (Join-Path $jniDir "libtgbalancer.so") -Force
    }

    # Package clean distribution bundle
    $stageDir = Join-Path $OutDir "stage-$($t.Name)"
    New-Item -ItemType Directory -Force -Path $stageDir | Out-Null
    Copy-Item $binPath (Join-Path $stageDir ("tgbalancer" + $t.Ext))
    Copy-Item "config.example.json" (Join-Path $stageDir "config.example.json")
    Copy-Item "README.md" (Join-Path $stageDir "README.md")

    if ($t.Bundle -eq "linux") {
        Copy-Item "deploy\tgbalancer.service" (Join-Path $stageDir "tgbalancer.service")
        Copy-Item "deploy\install-linux.sh" (Join-Path $stageDir "install-linux.sh")
    } elseif ($t.Bundle -eq "android") {
        Copy-Item "deploy\run-android-termux.sh" (Join-Path $stageDir "run-android-termux.sh")
    }

    if ($t.Archive -eq "zip") {
        $archivePath = Join-Path $OutDir "tgbalancer-$Version-$($t.Name).zip"
        Compress-Archive -Path "$stageDir\*" -DestinationPath $archivePath -Force
    } else {
        $archivePath = Join-Path $OutDir "tgbalancer-$Version-$($t.Name).tar.gz"
        & tar -czf $archivePath -C $stageDir .
        if ($LASTEXITCODE -ne 0) {
            throw "tar failed for $($t.Name)"
        }
    }

    Remove-Item -Recurse -Force $stageDir

    $binHash = (Get-FileHash -Algorithm SHA256 $binPath).Hash.ToLower()
    $arcHash = (Get-FileHash -Algorithm SHA256 $archivePath).Hash.ToLower()
    $Checksums += "$binHash  $binName"
    $Checksums += "$arcHash  $(Split-Path -Leaf $archivePath)"
}

Remove-Item Env:CGO_ENABLED,Env:GOOS,Env:GOARCH,Env:GOARM -ErrorAction SilentlyContinue

$Checksums | Set-Content -Path (Join-Path $OutDir "SHA256SUMS.txt") -Encoding ascii
Write-Host ""
Write-Host "Build complete! Artifacts in $OutDir\ (and Android jniLibs populated):"
Get-ChildItem $OutDir | Format-Table Name,Length,LastWriteTime -AutoSize
