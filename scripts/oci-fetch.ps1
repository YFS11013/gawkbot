param(
  [string]$Repo = 'trycua/xfce-cua',
  [string]$Ref  = 'sha256:274eb636f5cf3fc58f705916ee72b7a701270b3877369d08533a385c5325be9b',
  [string]$Tag  = 'trycua/xfce-cua:local',
  [string]$Work = (Join-Path $env:TEMP 'oci-fetch'),
  [string]$OutTar = (Join-Path $env:TEMP 'oci-fetch.tar'),
  [string]$Log  = (Join-Path $env:TEMP 'oci-fetch.log'),
  [string]$Proxy = 'http://127.0.0.1:7890',
  [switch]$NoProxy,
  [switch]$KeepLayersCompressed = $true
)
$ErrorActionPreference = 'Stop'
$Aria2 = (Get-Command aria2c -ErrorAction SilentlyContinue).Source
if (-not $Aria2) { $Aria2 = (Get-ChildItem "$env:LOCALAPPDATA\Microsoft\WinGet\Packages\aria2.aria2_*\aria2c.exe" -Recurse -ErrorAction SilentlyContinue | Select-Object -First 1).FullName }
if (-not $Aria2) { throw 'aria2c not found' }
New-Item -ItemType Directory -Force -Path $Work | Out-Null
function LogLine([string]$m) { "$(Get-Date -Format o) $m" | Add-Content -LiteralPath $Log }
function ProxyArgs { $p = @{}; if (-not $NoProxy) { $p.Proxy = $Proxy }; $p }
function Get-Token {
  $u = "https://auth.docker.io/token?service=registry.docker.io&scope=repository:${Repo}:pull"
  for ($i = 1; $i -le 8; $i++) {
    try {
      if ($i % 2 -eq 1 -and -not $NoProxy) { return (Invoke-RestMethod -Uri $u -TimeoutSec 20 -Proxy $Proxy).token }
      return (Invoke-RestMethod -Uri $u -TimeoutSec 20).token
    } catch { Start-Sleep -Seconds 2 }
  }
  throw "token fetch failed after retries"
}
function Get-Manifest([string]$r, [string]$Accept) {
  $h = @{ Authorization = "Bearer $(Get-Token)"; Accept = $Accept }
  $pa = ProxyArgs
  Invoke-RestMethod -Uri "https://registry-1.docker.io/v2/${Repo}/manifests/$r" -Headers $h -TimeoutSec 60 @pa
}
LogLine "resolve $Repo@$Ref"
$indexAccept = 'application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
$top = Get-Manifest $Ref $indexAccept
$man = $top
if ($top.manifests) {
  $amd = $top.manifests | Where-Object { $_.platform.architecture -eq 'amd64' -and $_.platform.os -eq 'linux' } | Select-Object -First 1
  if (-not $amd) { $amd = $top.manifests[0] }
  LogLine "platform manifest $($amd.digest)"
  $man = Get-Manifest $amd.digest 'application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json'
}
$blobs = @($man.config) + @($man.layers)
LogLine "blobs=$($blobs.Count) total_MB=$([math]::Round((($blobs | Measure-Object size -Sum).Sum)/1MB,1))"
foreach ($b in $blobs) {
  $name = ($b.digest -replace 'sha256:', '') + '.blob'
  $dest = Join-Path $Work $name
  if ((Test-Path $dest) -and (Get-Item $dest).Length -eq $b.size) { LogLine "cached $name"; continue }
  $done = $false
  for ($try = 1; $try -le 40 -and -not $done; $try++) {
    $tok = Get-Token
    $a = @('-c', '--max-tries=2', '--auto-file-renaming=false', '--allow-overwrite=true', '-x', '8', '-s', '8',
      "--header=Authorization: Bearer $tok", '-d', $Work, '-o', $name,
      "https://registry-1.docker.io/v2/${Repo}/blobs/$($b.digest)")
    if (-not $NoProxy) { $a = @("--all-proxy=$Proxy") + $a }
    & $Aria2 @a *>> $Log
    if ($LASTEXITCODE -eq 0 -and (Test-Path $dest) -and (Get-Item $dest).Length -eq $b.size) { $done = $true; LogLine "ok $name" }
    else { LogLine "retry $try $name size=$((Get-Item $dest -ErrorAction SilentlyContinue).Length)/$($b.size)" }
  }
  if (-not $done) { LogLine "FAILED $name"; exit 1 }
}
$configName = 'config.json'
Copy-Item (Join-Path $Work (($man.config.digest -replace 'sha256:', '') + '.blob')) (Join-Path $Work $configName) -Force
$layerNames = @($man.layers | ForEach-Object { ($_.digest -replace 'sha256:', '') + '.blob' })
$entry = @{ Config = $configName; RepoTags = @($Tag); Layers = $layerNames }
$manifestJson = ConvertTo-Json -Depth 6 -AsArray -InputObject $entry
[IO.File]::WriteAllText((Join-Path $Work 'manifest.json'), $manifestJson, (New-Object Text.UTF8Encoding($false)))
Push-Location $Work
try { tar -cf $OutTar manifest.json $configName @layerNames } finally { Pop-Location }
LogLine "tar written $OutTar size_MB=$([math]::Round((Get-Item $OutTar).Length/1MB,1))"
& msb load -i $OutTar -t $Tag *>> $Log
LogLine "msb load exit=$LASTEXITCODE"
exit $LASTEXITCODE
