# wav-converter

Conversor portable y recursivo de WAV a **PCM signed little-endian de 16 bits,
44.100 Hz y estereo**, con FFmpeg incluido. No necesita instalar Python,
FFmpeg ni aplicaciones adicionales para convertir. Funciona sin Internet.

Incluye **interfaz grafica** con explorador de carpetas, analisis previo,
confirmacion, progreso, cancelacion, consulta del registro y revision opcional
de archivos danados. Los scripts originales siguen disponibles como alternativa.

## Descargar

Descarga el ZIP adjunto a la [ultima version](https://github.com/patseho/wav_converter/releases/latest)
y descomprimelo en una carpeta nueva. Los archivos automaticos de codigo fuente
de GitHub no incluyen el paquete portable completo.

## Sistemas

- Windows x64, Windows 10/11.
- Linux x64 con entorno de escritorio.
- Interfaz macOS: macOS 13 o posterior, Intel y Apple Silicon.
- Scripts macOS: macOS 12 o posterior, con los mismos FFmpeg incluidos.
- Para la interfaz: navegador moderno (Edge, Chrome, Firefox o Safari actualizado).
- Selector nativo: Windows PowerShell 5.1 en Windows, `osascript` en macOS,
  o `zenity`, `kdialog`, `yad` o `qarma` en Linux. Si no hay selector nativo
  disponible, la misma opcion abre el explorador integrado.
- Para los scripts: PowerShell 5.1/7 en Windows o Bash en Linux/macOS.

Copia o descomprime **la carpeta completa**, incluida `bin`, en cualquier
ordenador o pendrive. Los ejecutables de un sistema no sirven en otro:
la aplicacion y los scripts seleccionan los adecuados automaticamente.

## Interfaz grafica: abrir y seleccionar

No necesitas abrir una terminal ni instalar Go o Python:

| Sistema | Abrir con doble clic |
| --- | --- |
| Windows | `wav-converter.exe` |
| Linux | `wav-converter-linux` |
| macOS Intel o Apple Silicon | `wav-converter.app` (universal) |

Cada sistema usa su propio lanzador: no existe un ejecutable comun a los tres.
La aplicacion macOS detecta la arquitectura y usa el FFmpeg correspondiente.

1. Pulsa **Seleccionar carpeta**. La aplicacion detecta el sistema y abre el
   selector nativo disponible (Windows, macOS o el entorno Linux). Si no hay
   uno disponible o no puede abrirse, se abre el explorador integrado, que
   permite subir con **Volver un nivel** o `..`.
   En el explorador integrado, macOS muestra el nombre del punto de montaje;
   Linux muestra la etiqueta cuando esta disponible. Si no se puede leer una
   etiqueta, se indica junto a la ruta.
   Tambien se muestra el sistema de archivos de los volumenes disponibles y
   se avisa si el destino no es FAT/FAT32. La compatibilidad varia por modelo;
   la aplicacion no formatea unidades.
2. Elige guardar copias o sobrescribir. Puedes seleccionar el destino o
   escribir una carpeta nueva; dejarlo vacio usa `WAV-CDJ` dentro del origen.
   Elige la velocidad: **Normal** convierte un archivo a la vez y **Rapida**
   hasta dos. Cambiar la velocidad no requiere volver a analizar.
3. Pulsa **Analizar archivos** y revisa cuantos WAV se han detectado, cuantos
   se convertiran, cuales se omiten y cuantos han dado error.
4. Pulsa **Revisar y confirmar**. Sobrescribir exige ademas marcar la casilla
   de consentimiento. No se convierte nada antes de esta confirmacion.
5. Consulta el progreso, cancela si es necesario o abre **Ver registro**.
   Cancelar conserva los archivos ya convertidos y limpia el temporal actual.
6. Usa **Salir** al terminar; despues puedes cerrar la pestana.

El analisis de la interfaz revisa hasta cuatro archivos en paralelo (o menos
en equipos con menos procesadores). El tiempo depende tambien del disco;
los scripts de terminal siguen analizando secuencialmente.
Ambas velocidades verifican completamente cada resultado y mantienen el
registro y la cancelacion. En discos lentos el modo rapido puede no mejorar
la velocidad. Al cancelar se conservan las conversiones terminadas, incluidas
las que terminen justo en ese momento.

Al cambiar el modo o destino, o terminar la eliminacion, la interfaz actualiza
los resultados automaticamente. Recorre de nuevo las carpetas y reutiliza en
memoria los resultados de archivos sin cambios; comprueba los nuevos, cambiados
y los destinos correspondientes. Cambiar de origen requiere un analisis completo.
**Analizar archivos** fuerza siempre un analisis completo y permite reintentar
errores de conversion anteriores. La cache solo dura mientras la aplicacion
esta abierta. Se identifica cada archivo por su identidad, tamano y fecha:
si su contenido cambia sin alterar estos datos, ejecuta un analisis completo.
No modifiques la biblioteca durante el analisis o la conversion.

### Eliminar archivos danados (opcional)

Cuando haya errores, **Revisar archivos danados para eliminar** verifica los
archivos de origen afectados. Solo ofrece archivos para los que FFmpeg
indique un error explicito de datos invalidos; no se seleccionan errores de
permisos, acceso al disco, conflictos de destino o archivos que se puedan
decodificar. La verificacion lee y decodifica el archivo completo, por lo
que puede tardar.

La ventana muestra **todas las rutas** propuestas y los archivos descartados
con sus motivos. No se elimina nada sin marcar la casilla y pulsar
**Eliminar archivos danados**. La eliminacion es **permanente**, no utiliza
la papelera. Haz una copia de seguridad antes de confirmar.

Antes de borrar, se vuelve a verificar cada archivo y se omite si ha cambiado
o ya no se confirma el error. Despues se eliminan unicamente sus carpetas
contenedoras que hayan quedado vacias, hasta llegar al origen: el origen no
se elimina y no se siguen enlaces. Se registra la operacion en un archivo
`wav-converter-limpieza-*.log` en el origen. Si cancelas, los archivos que
ya se hayan eliminado no se recuperan. Si cancelas, vuelve a analizar antes de convertir.
No modifiques la biblioteca ni cambies enlaces durante la revision o borrado.

La ventana se muestra en tu navegador, pero es una aplicacion **local**, no
una web alojada en Internet. El ejecutable abre un servidor solo en
`127.0.0.1`, en un puerto libre y con un identificador aleatorio de sesion.
No sube archivos ni usa servicios externos. La interfaz incluye su propio
explorador: no depende de que el navegador permita abrir un selector nativo
de carpetas.

Cerrar la pestana no cancela una conversion en curso. Cuando no hay operacion
activa, el proceso termina automaticamente tras dos minutos sin interfaz.
Para un cierre inmediato, usa **Salir**. No compartas la direccion local de
la sesion. No inicies varias instancias sobre la misma biblioteca.

Los lanzadores no tienen certificado comercial de firma. Windows SmartScreen
o macOS pueden mostrar un aviso: revisa la procedencia y las politicas del
equipo antes de autorizarlos. La aplicacion no desactiva estas protecciones.
En Linux, algunos gestores de archivos pueden pedir permiso para ejecutar.
Si se pierden los permisos al descomprimir, consulta las instrucciones `chmod`
de abajo y aplica tambien `chmod +x wav-converter-linux` en Linux, o
`chmod +x wav-converter.app/Contents/MacOS/wav-converter` en macOS.

## Alternativa: script de Windows

Abre PowerShell en esta carpeta y ejecuta:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\wav-converter.ps1
```

La opcion de politica solo se aplica a este proceso; no cambia la configuracion
permanente del equipo. Las politicas de empresa pueden impedir su ejecucion.

## Alternativa: script de Linux y macOS

Abre Terminal en esta carpeta:

```bash
chmod +x bin/linux-x64/ffmpeg bin/linux-x64/ffprobe
bash ./wav-converter.sh
```

En un Mac, sustituye la primera linea por la correspondiente:

```bash
# Apple Silicon
chmod +x bin/macos-arm64/ffmpeg bin/macos-arm64/ffprobe
# Intel
chmod +x bin/macos-x64/ffmpeg bin/macos-x64/ffprobe
```

El ZIP conserva permisos de ejecucion, pero algunos descompresores o discos
pueden perderlos. Si el pendrive esta montado con `noexec`, copia el paquete
a una carpeta local. En macOS, si el sistema bloquea un ejecutable descargado,
revisa el aviso y autoriza su apertura desde Privacidad y seguridad solo si
confias en su procedencia; el script no desactiva estas protecciones.

## Uso de los scripts

1. Introduce la carpeta de origen: puede ser una carpeta local o un disco
   externo montado, por ejemplo `E:\Musica`, `/media/usuario/USB/Musica` o
   `/Volumes/USB/Musica`. En Terminal introduce la ruta sin comillas ni
   escapes de shell; los espacios y corchetes se admiten.
2. Elige **1: copias** (predeterminado) o **2: sobrescribir originales**.
3. En modo copias, elige el destino o pulsa Intro para usar `WAV-CDJ` dentro
   del origen. Se conserva la estructura de subcarpetas.
4. Espera al analisis: muestra detectados, conversiones previstas,
   compatibles, ya convertidos y errores. Puede tardar con cientos de pistas.
5. Escribe **SI** para confirmar. Cualquier otra respuesta cancela sin
   modificar los WAV ni crear la carpeta de destino o un registro.

## Omisiones y seguridad

- Los WAV que ya sean PCM de 16 bits, 44.100 Hz y estereo **se omiten**:
  no se convierten ni se copian al destino. No se genera una copia completa
  de la biblioteca.
- Si el destino esta dentro del origen, se excluye su contenido del analisis.
  Los enlaces simbolicos y directorios enlazados no se recorren.
- Si existe una copia compatible con fecha igual o posterior al original,
  se considera ya convertida y no se modifica. Es una comprobacion de formato
  y fecha, no una comparacion del contenido musical.
- Si un destino ya existe pero es incompatible, ilegible o mas antiguo,
  se registra un error y no se sobreescribe. Retira esa copia o elige otro
  destino si quieres regenerarla.
- Cada conversion se escribe en un temporal junto al destino. Se comprueba
  su formato y se decodifica entera antes de publicarla o sustituir el original.
  Los errores de decodificacion se consideran fallos de conversion.
- La interfaz comprueba tambien que el original no haya cambiado de tamano
  o fecha desde el analisis. Si cambia, lo registra como error sin sustituirlo.
- Un fallo de analisis o conversion se registra y no detiene los demas
  archivos. Un fallo global (por ejemplo, no poder recorrer la carpeta,
  escribir el registro o limpiar un temporal) detiene la ejecucion con error.
- Los registros `wav-converter-*.log` se guardan en el destino en modo copias,
  y en el origen en modo sobrescribir. Incluyen rutas, exitos, errores y resumen.
- Los archivos originales compatibles no se validan mediante una decodificacion
  completa: su omision se basa en los datos de formato.
- No ejecutes dos conversiones simultaneas sobre la misma biblioteca ni edites
  los originales durante la operacion. No desconectes el disco.
- En modo sobrescribir, haz antes una copia de seguridad. La sustitucion requiere
  soporte del sistema de archivos; si falla, se registra el error. El temporal
  necesita espacio adicional equivalente al WAV de salida.

Se aplica dither triangular al reducir la precision. No se normaliza el volumen.
No se garantiza conservar todas las etiquetas, caratulas, marcas o metadatos
especificos de otras aplicaciones.

Este formato es conservador, pero la compatibilidad final depende del modelo
de CDJ, el sistema de archivos y el soporte utilizado. Prueba algunas pistas
en tu equipo antes de convertir toda la biblioteca. Los WAV superiores a 4 GiB
usan RF64 y pueden no reproducirse en un CDJ. Esto no crea un CD de audio ni
formatea el pendrive.

**Codigos de salida:** 0 = terminado sin errores o cancelado; 1 = hubo errores;
en Bash, 130/143 = interrupcion por senal. Estos codigos corresponden a los
scripts; la interfaz muestra los resultados y errores en pantalla.

## Mantenimiento y pruebas

Los binarios portables se buscan en `bin/windows-x64`, `bin/linux-x64`,
`bin/macos-x64` o `bin/macos-arm64`. Si falta alguno, se busca en `PATH`.
No hay descargas automaticas durante una conversion.
Consulta `THIRD-PARTY.txt` dentro de `wav-converter` para procedencia y licencias.

### Pruebas y compilacion (solo desarrollo)

La interfaz esta implementada en Go, sin modulos externos, con HTML/CSS/JS
incrustado en los ejecutables. Go no es necesario para usar el paquete.

Desde `wav-converter/gui`, con Go instalado:

```text
go test ./...
go vet ./...
```

La prueba ampliada `TestBatch202RealConversions` se activa definiendo
`WAV_CONVERTER_BATCH=1`; convierte 202 WAV y comprueba su omision al repetir.
Las pruebas habituales verifican conversiones reales, errores por archivo,
sobrescritura, originales modificados, cancelacion, confirmacion y rutas.

Para reconstruir los cuatro binarios (Windows x64, Linux x64 y las dos
arquitecturas macOS), la aplicacion universal macOS y el ZIP, desde la raiz
del repositorio y con Go y Python 3 instalados:

```text
python wav-converter/gui/build.py
```

El empaquetado incluye este README, conserva permisos de ejecucion y comprueba
el CRC del ZIP. La carpeta `wav-converter/bin` debe contener previamente los
FFmpeg/FFprobe correspondientes; tras clonar, ejecuta `git lfs pull` para
descargarlos. El ZIP y los lanzadores compilados son locales y no se versionan.

Pruebas de los scripts originales, desde `wav-converter` y con Python 3 instalado:

```powershell
python .\tests\test_conversion.py
```

```bash
python3 ./tests/test_conversion.py
```

Las pruebas usan WAV reales, incluyen lotes de mas de 200 archivos, conversiones
repetidas, errores, cancelacion y conservacion de originales cuando falla una
conversion. Se prueban los interpretes disponibles del sistema actual.
Los binarios macOS se han comprobado por arquitectura y dependencias del sistema,
pero la ejecucion de las pruebas en un Mac queda pendiente.
