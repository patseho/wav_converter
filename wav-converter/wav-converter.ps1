#requires -Version 5.1
[CmdletBinding()]
param()

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

function Read-FullPath {
    param([string]$Prompt, [string]$Default)
    $value = (Read-Host $Prompt).Trim().Trim('"')
    if (-not $value) { $value = $Default }
    if (-not $value) { throw 'La ruta no puede estar vacia.' }
    return [IO.Path]::GetFullPath([Environment]::ExpandEnvironmentVariables($value))
}

function Test-InDirectory {
    param([string]$Path, [string]$Directory)
    $prefix = $Directory.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
    return $Path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)
}

function Get-WavFiles {
    param([string]$Root, [string]$ExcludedDirectory)
    $directories = [Collections.Generic.Stack[string]]::new()
    $directories.Push($Root)
    while ($directories.Count -gt 0) {
        foreach ($entry in (Get-ChildItem -LiteralPath $directories.Pop() -Force)) {
            if ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) { continue }
            if ($entry.PSIsContainer) {
                if (-not $ExcludedDirectory -or $entry.FullName -ine $ExcludedDirectory.TrimEnd('\', '/')) {
                    $directories.Push($entry.FullName)
                }
            }
            elseif ($entry.Extension -ieq '.wav' -and $entry.Name -notlike '.wav-converter.*.wav') {
                $entry
            }
        }
    }
}

function Get-AudioInfo {
    param([string]$Path)
    $raw = & $script:ffprobe -v error -select_streams a -show_entries stream=codec_name,sample_rate,channels -of json -i $Path 2>&1
    if ($LASTEXITCODE -ne 0) { throw "ffprobe: $($raw -join ' ')" }
    $data = ($raw -join "`n") | ConvertFrom-Json
    if (@($data.streams).Count -ne 1) { throw 'Se requiere exactamente una pista de audio.' }
    return $data.streams[0]
}

function Test-Compatible {
    param($Info)
    return ($Info.codec_name -eq 'pcm_s16le' -and
        $Info.sample_rate -eq '44100' -and $Info.channels -eq 2)
}

function Write-RunLog {
    param([string]$Message)
    $line = '{0} {1}' -f (Get-Date -Format o), ($Message -replace '[\r\n]+', ' ')
    Add-Content -LiteralPath $script:logPath -Value $line -Encoding UTF8
}

try {
    foreach ($tool in @('ffmpeg', 'ffprobe')) {
        $bundled = Join-Path $PSScriptRoot "bin\windows-x64\$tool.exe"
        if ([IO.File]::Exists($bundled)) {
            Set-Variable -Name $tool -Scope Script -Value $bundled
        }
        else {
            $command = Get-Command $tool -CommandType Application -ErrorAction SilentlyContinue
            if (-not $command) { throw "Falta $tool. Conserva la carpeta bin junto al script." }
            Set-Variable -Name $tool -Scope Script -Value $command.Source
        }
    }
    Write-Host 'Destino: WAV PCM de 16 bits, 44100 Hz, estereo. Se necesita espacio libre.'
    $root = Read-FullPath 'Carpeta de origen (tambien USB o disco externo)' ''
    if (-not [IO.Directory]::Exists($root)) { throw "No existe la carpeta: $root" }
    $mode = (Read-Host 'Modo: [1] copias en otra carpeta (predeterminado), [2] sobrescribir originales').Trim()
    if (-not $mode) { $mode = '1' }
    if ($mode -notin @('1', '2')) { throw 'Modo no valido: elige 1 o 2.' }
    $destination = $null
    if ($mode -eq '1') {
        $default = Join-Path $root 'WAV-CDJ'
        $destination = Read-FullPath "Carpeta de destino [$default]" $default
        if ($destination.TrimEnd('\', '/') -eq $root.TrimEnd('\', '/')) {
            throw 'Para usar la misma carpeta, elige el modo sobrescribir.'
        }
        if ([IO.File]::Exists($destination)) { throw 'El destino es un archivo, no una carpeta.' }
    }

    $excludedDirectory = ''
    if ($destination -and (Test-InDirectory $destination $root)) { $excludedDirectory = $destination }
    $files = @(Get-WavFiles $root $excludedDirectory)
    $jobs = [Collections.Generic.List[object]]::new()
    $scanErrors = [Collections.Generic.List[string]]::new()
    $compatible = 0
    $existing = 0
    $prefix = $root.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
    Write-Host 'Analizando archivos; no se modificara ningun WAV hasta confirmar...'
    foreach ($file in $files) {
        try {
            if (Test-Compatible (Get-AudioInfo $file.FullName)) {
                $compatible++
                continue
            }
            $target = $file.FullName
            if ($destination) {
                $target = Join-Path $destination $file.FullName.Substring($prefix.Length)
                if (Test-Path -LiteralPath $target) {
                    if ((Test-Compatible (Get-AudioInfo $target)) -and
                        [IO.File]::GetLastWriteTimeUtc($target) -ge $file.LastWriteTimeUtc) {
                        $existing++
                        continue
                    }
                    throw "El destino ya existe y no es una conversion compatible mas reciente: $target"
                }
            }
            $jobs.Add([pscustomobject]@{ Source = $file.FullName; Target = $target })
        }
        catch {
            $message = "ERROR de analisis [$($file.FullName)]: $($_.Exception.Message)"
            $scanErrors.Add($message)
            Write-Warning $message
        }
    }

    Write-Host ("Detectados: {0}; a convertir: {1}; compatibles: {2}; ya convertidos: {3}; errores: {4}" -f
        $files.Count, $jobs.Count, $compatible, $existing, $scanErrors.Count)
    Write-Host 'Los archivos compatibles se omiten, no se copian.'
    if ($mode -eq '2') { Write-Warning 'Se sustituiran los originales NO compatibles. Haz una copia de seguridad.' }
    $answer = (Read-Host 'Aplicar operacion y guardar registro? Escribe SI para confirmar').Trim()
    if ($answer -ine 'SI') { Write-Host 'Cancelado. No se han modificado archivos.'; exit 0 }

    $logDirectory = $root
    if ($destination) {
        [IO.Directory]::CreateDirectory($destination) | Out-Null
        $logDirectory = $destination
    }
    $script:logPath = Join-Path $logDirectory ("wav-converter-{0}-{1}.log" -f (Get-Date -Format 'yyyyMMdd-HHmmss'), [guid]::NewGuid().ToString('N'))
    Write-RunLog "Inicio. Modo=$mode Origen=[$root] Destino=[$destination]"
    foreach ($message in $scanErrors) { Write-RunLog $message }
    $converted = 0
    $failed = $scanErrors.Count
    $index = 0
    foreach ($job in $jobs) {
        $index++
        $temporary = $null
        $failure = $null
        try {
            Write-Host "[$index/$($jobs.Count)] $($job.Source)"
            $directory = [IO.Path]::GetDirectoryName($job.Target)
            [IO.Directory]::CreateDirectory($directory) | Out-Null
            $temporary = Join-Path $directory ('.wav-converter.' + [guid]::NewGuid().ToString('N') + '.wav')
            $handle = [IO.File]::Open($temporary, [IO.FileMode]::CreateNew)
            $handle.Dispose()
            $details = & $script:ffmpeg -hide_banner -loglevel error -xerror -nostdin -y -i $job.Source -map 0:a:0 -vn -ac 2 -af 'aresample=44100:osf=s16:dither_method=triangular' -c:a pcm_s16le -rf64 auto -f wav $temporary 2>&1
            if ($LASTEXITCODE -ne 0) { throw "ffmpeg: $($details -join ' ')" }
            if (-not (Test-Compatible (Get-AudioInfo $temporary))) {
                throw 'El resultado no tiene el formato solicitado.'
            }
            $details = & $script:ffmpeg -hide_banner -loglevel error -xerror -nostdin -i $temporary -map 0:a:0 -f null - 2>&1
            if ($LASTEXITCODE -ne 0) { throw "Fallo al verificar el audio: $($details -join ' ')" }
            if ($mode -eq '2') {
                [IO.File]::Replace($temporary, $job.Target, [NullString]::Value)
            }
            else {
                [IO.File]::Move($temporary, $job.Target)
            }
            $temporary = $null
        }
        catch {
            $failure = $_.Exception.Message
        }
        finally {
            if ($temporary -and [IO.File]::Exists($temporary)) {
                Remove-Item -LiteralPath $temporary -Force
            }
        }
        if ($failure) {
            $failed++
            Write-Warning "ERROR [$($job.Source)]: $failure"
            Write-RunLog "ERROR [$($job.Source)]: $failure"
        }
        else {
            $converted++
            Write-RunLog "OK [$($job.Source)] -> [$($job.Target)]"
        }
    }
    $summary = "Convertidos: $converted; compatibles: $compatible; ya convertidos: $existing; errores: $failed"
    Write-RunLog $summary
    Write-Host $summary
    Write-Host "Registro: $script:logPath"
    if ($failed -gt 0) { exit 1 }
}
catch {
    Write-Error "No se puede continuar: $($_.Exception.Message)" -ErrorAction Continue
    exit 1
}
