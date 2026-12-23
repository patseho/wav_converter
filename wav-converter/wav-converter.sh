#!/usr/bin/env bash
# Compatible with the Bash 3.2 included in macOS.
set -o pipefail

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
for tool in find mktemp mkdir mv rm date uname; do
    command -v "$tool" >/dev/null 2>&1 || die "No se encuentra $tool en PATH."
done
script_parent=${BASH_SOURCE[0]%/*}
[[ "$script_parent" != "${BASH_SOURCE[0]}" ]] || script_parent=.
script_directory=$(cd -P -- "$script_parent" && pwd -P) || die 'No se pudo localizar el script.'
case "$(uname -s):$(uname -m)" in
    Linux:x86_64) platform=linux-x64 ;;
    Darwin:x86_64) platform=macos-x64 ;;
    Darwin:arm64) platform=macos-arm64 ;;
    *) die 'Sistema no soportado. Usa PowerShell en Windows; Bash en Linux x64 o macOS.' ;;
esac
ffmpeg="$script_directory/bin/$platform/ffmpeg"
ffprobe="$script_directory/bin/$platform/ffprobe"
for tool in ffmpeg ffprobe; do
    bundled="$script_directory/bin/$platform/$tool"
    if [[ -f "$bundled" ]]; then
        [[ -x "$bundled" ]] || die "Sin permiso de ejecucion: $bundled. Consulta README.md (chmod +x)."
    else
        resolved=$(command -v "$tool") || die "Falta $tool. Conserva la carpeta bin junto al script."
        if [[ "$tool" == ffmpeg ]]; then ffmpeg=$resolved; else ffprobe=$resolved; fi
    fi
done

manifest=''
temporary=''
cleanup() {
    if [[ -n "$temporary" && -e "$temporary" ]]; then
        rm -- "$temporary" || printf 'ERROR: no se pudo eliminar %s\n' "$temporary" >&2
    fi
    if [[ -n "$manifest" && -e "$manifest" ]]; then
        rm -- "$manifest" || printf 'ERROR: no se pudo eliminar %s\n' "$manifest" >&2
    fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

prompt() {
    printf '%s: ' "$1"
    IFS= read -r reply || die 'No se pudo leer la respuesta.'
}

directory_path() {
    local remaining=$1 result=/ component
    [[ "$remaining" == /* ]] || remaining="$PWD/$remaining"
    while [[ -n "$remaining" ]]; do
        component=${remaining%%/*}
        if [[ "$remaining" == */* ]]; then remaining=${remaining#*/}; else remaining=''; fi
        case "$component" in
            ''|.) continue ;;
            ..) result=${result%/*}; [[ -n "$result" ]] || result=/ ;;
            *)
                result="${result%/}/$component"
                if [[ -d "$result" ]]; then
                    result=$(cd -P -- "$result" && pwd -P) || return 1
                elif [[ -e "$result" || -L "$result" ]]; then
                    printf 'No es una carpeta: %s\n' "$result" >&2
                    return 1
                fi
                ;;
        esac
    done
    printf '%s' "$result"
}

audio_info() {
    local info
    info=$("$ffprobe" -v error -select_streams a \
        -show_entries stream=codec_name,sample_rate,channels -of csv=p=0 -i "$1" 2>&1) || {
        printf 'ffprobe: %s' "$info"
        return 1
    }
    info=${info//$'\r'/}
    if [[ -z "$info" || "$info" == *$'\n'* ]]; then
        printf 'Se requiere exactamente una pista de audio.'
        return 1
    fi
    printf '%s' "$info"
}

log() {
    local message=${*//$'\n'/ }
    printf '%s %s\n' "$(date '+%Y-%m-%dT%H:%M:%S%z')" "$message" >> "$log_path" ||
        die "No se puede escribir el registro: $log_path"
}

printf 'Destino: WAV PCM de 16 bits, 44100 Hz, estereo. Se necesita espacio libre.\n'
prompt 'Carpeta de origen (tambien USB o disco externo)'
[[ -n "$reply" ]] || die 'La ruta no puede estar vacia.'
root=$(cd -P -- "$reply" && pwd -P) || die 'No se pudo resolver el origen.'
[[ -d "$root" ]] || die "No existe la carpeta: $root"
prompt 'Modo: [1] copias en otra carpeta (predeterminado), [2] sobrescribir originales'
mode=${reply:-1}
[[ "$mode" == 1 || "$mode" == 2 ]] || die 'Modo no valido: elige 1 o 2.'
destination=''
if [[ "$mode" == 1 ]]; then
    default="${root%/}/WAV-CDJ"
    prompt "Carpeta de destino [$default]"
    destination=$(directory_path "${reply:-$default}") || die 'No se pudo resolver el destino.'
    [[ "$destination" != "$root" ]] || die 'Para usar la misma carpeta, elige el modo sobrescribir.'
    [[ ! -e "$destination" || -d "$destination" ]] || die 'El destino no es una carpeta.'
fi

manifest=$(mktemp) || die 'No se pudo crear el listado temporal.'
exclude_destination=false
if [[ -n "$destination" && "$destination" == "${root%/}/"* ]]; then
    exclude_destination=true
    # find -path interprets glob characters; the selected directory is a literal path.
    pattern=${destination//\\/\\\\}
    pattern=${pattern//\*/\\*}
    pattern=${pattern//\?/\\?}
    pattern=${pattern//\[/\\[}
    pattern=${pattern//\]/\\]}
    find "$root" -path "$pattern" -prune -o -type f -iname '*.wav' -print0 > "$manifest" ||
        die 'No se pudo recorrer el origen completo.'
else
    find "$root" -type f -iname '*.wav' -print0 > "$manifest" ||
        die 'No se pudo recorrer el origen completo.'
fi
sources=()
targets=()
scan_errors=()
detected=0
compatible=0
existing=0
printf 'Analizando archivos; no se modificara ningun WAV hasta confirmar...\n'
while IFS= read -r -d '' source; do
    [[ -f "$source" ]] || continue
    [[ "${source##*/}" != .wav-converter.*.wav ]] || continue
    [[ "$exclude_destination" != true || "$source" != "$destination/"* ]] || continue
    ((detected+=1))
    error=''
    if info=$(audio_info "$source"); then
        if [[ "$info" == 'pcm_s16le,44100,2' ]]; then
            ((compatible+=1))
            continue
        fi
        target=$source
        if [[ -n "$destination" ]]; then
            relative=${source#"${root%/}/"}
            target="$destination/$relative"
            if [[ -e "$target" || -L "$target" ]]; then
                if target_info=$(audio_info "$target") &&
                    [[ "$target_info" == 'pcm_s16le,44100,2' && ! "$source" -nt "$target" ]]; then
                    ((existing+=1))
                    continue
                fi
                error="El destino ya existe y no es una conversion compatible mas reciente: $target"
            fi
        fi
        if [[ -z "$error" ]]; then
            sources+=("$source")
            targets+=("$target")
            continue
        fi
    else
        error=$info
    fi
    message="ERROR de analisis [$source]: $error"
    scan_errors+=("$message")
    printf '%s\n' "$message" >&2
done < "$manifest"
rm -- "$manifest" || die 'No se pudo eliminar el listado temporal.'
manifest=''

printf 'Detectados: %s; a convertir: %s; compatibles: %s; ya convertidos: %s; errores: %s\n' \
    "$detected" "${#sources[@]}" "$compatible" "$existing" "${#scan_errors[@]}"
printf 'Los archivos compatibles se omiten, no se copian.\n'
if [[ "$mode" == 2 ]]; then
    printf 'ATENCION: se sustituiran los originales NO compatibles. Haz una copia de seguridad.\n'
fi
prompt 'Aplicar operacion y guardar registro? Escribe SI para confirmar'
case "$reply" in
    SI|si|Si|sI) ;;
    *) printf 'Cancelado. No se han modificado archivos.\n'; exit 0 ;;
esac

log_directory=$root
if [[ -n "$destination" ]]; then
    mkdir -p -- "$destination" || die 'No se pudo crear la carpeta de destino para el registro.'
    log_directory=$destination
fi
log_path="${log_directory%/}/wav-converter-$(date +%Y%m%d-%H%M%S)-$$-$RANDOM.log"
(set -o noclobber; : > "$log_path") ||
    die 'No se pudo crear el registro.'
log "Inicio. Modo=$mode Origen=[$root] Destino=[$destination]"
for message in "${scan_errors[@]}"; do log "$message"; done
converted=0
failed=${#scan_errors[@]}
for ((index=0; index<${#sources[@]}; index++)); do
    source=${sources[index]}
    target=${targets[index]}
    directory=${target%/*}
    printf '[%s/%s] %s\n' "$((index+1))" "${#sources[@]}" "$source"
    error=''
    if ! mkdir -p -- "$directory"; then
        error="No se pudo crear la carpeta: $directory"
    elif ! temporary=$(mktemp "$directory/.wav-converter.XXXXXXXX"); then
        error='No se pudo crear el WAV temporal.'
    elif ! details=$("$ffmpeg" -hide_banner -loglevel error -xerror -nostdin -y -i "$source" \
        -map 0:a:0 -vn -ac 2 -af 'aresample=44100:osf=s16:dither_method=triangular' \
        -c:a pcm_s16le -rf64 auto -f wav "$temporary" 2>&1); then
        error="ffmpeg: $details"
    elif ! info=$(audio_info "$temporary"); then
        error="No se pudo verificar el resultado: $info"
    elif [[ "$info" != 'pcm_s16le,44100,2' ]]; then
        error='El resultado no tiene el formato solicitado.'
    elif ! details=$("$ffmpeg" -hide_banner -loglevel error -xerror -nostdin -i "$temporary" \
        -map 0:a:0 -f null - 2>&1); then
        error="Fallo al verificar el audio: $details"
    elif [[ "$mode" == 2 ]]; then
        mv -f -- "$temporary" "$target" || error='No se pudo sustituir el original.'
    else
        mv -n -- "$temporary" "$target" || error='No se pudo guardar la conversion.'
        [[ ! -e "$temporary" ]] || error='El destino ya existe; no se ha sobrescrito.'
    fi
    if [[ -n "$temporary" && -e "$temporary" ]]; then
        rm -- "$temporary" || die "No se pudo eliminar el temporal: $temporary"
    fi
    temporary=''
    if [[ -n "$error" ]]; then
        ((failed+=1))
        printf 'ERROR [%s]: %s\n' "$source" "$error" >&2
        log "ERROR [$source]: $error"
    else
        ((converted+=1))
        log "OK [$source] -> [$target]"
    fi
done
summary="Convertidos: $converted; compatibles: $compatible; ya convertidos: $existing; errores: $failed"
log "$summary"
printf '%s\nRegistro: %s\n' "$summary" "$log_path"
if ((failed > 0)); then exit 1; fi
exit 0
