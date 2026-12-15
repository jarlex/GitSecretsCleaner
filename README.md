# Git Secret Cleaner

> Estado: MVP local en desarrollo. `scan` y `clean` operan sobre repositorios locales; `clean` genera un espejo bare verificado en una ruta nueva y no modifica el original. La publicación remota queda fuera del MVP inicial.

## Descripción

Git Secret Cleaner es una aplicación local que permite eliminar información sensible del historial de un repositorio GitHub o GitHub Enterprise. A partir de la URL del repositorio y uno o varios secretos introducidos por el usuario, identifica sus apariciones, reescribe los commits afectados y permite publicar el historial saneado en el repositorio remoto.

El objetivo es eliminar el valor comprometido sin borrar innecesariamente los archivos ni perder sus cambios legítimos. La herramienta funciona sobre una copia aislada y no modifica el repositorio remoto hasta recibir una confirmación explícita.

> **Importante:** eliminar un secreto de Git no lo invalida. Revoca o rota las credenciales comprometidas antes de iniciar la limpieza. Reescribir el historial cambia los hashes de los commits afectados y de sus descendientes, y puede invalidar firmas y afectar a pull requests.

## Funcionalidades

Las siguientes funcionalidades describen el objetivo del producto; no todas están implementadas todavía.

- Aceptar repositorios públicos y privados mediante URL HTTPS o SSH, incluyendo GitHub Enterprise.
- Autenticación mediante SSH, Git Credential Manager o GitHub CLI, reutilizando las credenciales existentes cuando sea posible.
- Buscar uno o varios secretos por coincidencia literal exacta, sensible a mayúsculas y minúsculas.
- Analizar todas las ramas y etiquetas accesibles, no solamente la rama principal.
- Detectar apariciones en versiones históricas de archivos de texto y mensajes de commits y etiquetas anotadas.
- Mostrar ramas, rutas, hashes y número de coincidencias, sin mostrar los valores secretos.
- Reemplazar el secreto por `***REMOVED***` o un texto configurable que no contenga el secreto.
- Eliminar archivos completos del historial como modalidad alternativa, incluyendo las rutas históricas indicadas por el usuario.
- Generar una simulación y un informe de impacto antes de publicar cambios.
- Reescribir el historial en una copia local aislada y comprobar el resultado.
- Publicar las ramas y etiquetas modificadas mediante un force push controlado y autorizado.
- Generar un informe final en JSON o Markdown, sin incluir secretos ni diffs que los expongan.

## Flujo de trabajo

```mermaid
flowchart TD
    A[Introducir URL del repositorio] --> B[Autenticar y clonar en espacio aislado]
    B --> C[Introducir secretos de forma segura]
    C --> D[Analizar historial y referencias]
    D --> E[Mostrar informe de impacto]
    E --> F{Confirmar limpieza local}
    F -->|No| Z[Cancelar y limpiar temporales]
    F -->|Sí| G[Reescribir historial]
    G --> H[Verificar contenido y refs]
    H --> I{Verificación correcta}
    I -->|No| X[Bloquear publicación]
    I -->|Sí| J{Confirmar publicación remota}
    J -->|No| K[Conservar resultado local si se solicita]
    J -->|Sí| L[Comprobar refs remotas y publicar]
    L --> M[Verificar remoto y generar informe]
```

### 1. Análisis

- Validar la URL, el servidor autorizado, la conectividad y la disponibilidad de las dependencias.
- Crear un clon espejo nuevo en un directorio temporal con permisos restrictivos.
- Registrar las referencias remotas y sus hashes originales para detectar cambios concurrentes.
- Recorrer los objetos alcanzables desde las referencias descargadas, deduplicando blobs por hash cuando sea posible.
- Buscar coincidencias en contenido textual y mensajes. Identificar las referencias y commits relacionados con cada hallazgo.
- Señalar coincidencias en binarios, rutas, metadatos u otros objetos que el motor no pueda sanear. Informar de referencias inaccesibles y análisis incompletos.

### 2. Limpieza local

Utilizar `git-filter-repo` como motor de reescritura, en lugar de implementar desde cero la manipulación de objetos Git.

Para secretos de una sola línea representables de forma inequívoca en el formato de reglas, generar un archivo temporal de sustituciones y utilizar:

```bash
# Ejemplo interno; el archivo se genera de manera segura, no manualmente.
git filter-repo --sensitive-data-removal \
  --replace-text /ruta/privada/reglas.txt \
  --replace-message /ruta/privada/reglas.txt
```

Para eliminar un archivo completo:

```bash
git filter-repo --sensitive-data-removal \
  --invert-paths --path config/credentials.json
```

El motor debe tratar los secretos como datos literales, nunca como expresiones ejecutables. Para valores multilínea o incompatibles con la sintaxis de reglas, usar callbacks fijos y probados que reciban los datos por un canal privado, o rechazar el caso explícitamente en el MVP. No interpolar secretos en código, argumentos o comandos de shell.

No utilizar `--force` para saltarse la comprobación de clon nuevo. Registrar el mapa de commits antiguos a nuevos cuando esté disponible. La conservación de la topología, autoría y fechas se buscará en la medida en que lo permita la reescritura; los commits vacíos redundantes pueden desaparecer.

### 3. Verificación

- Repetir el análisis sobre el historial resultante, incluidas todas las ramas y etiquetas que se publicarán.
- Comprobar la integridad del repositorio mediante `git fsck --full`.
- Comparar las referencias y los cambios de contenido esperados, detectar eliminaciones inesperadas y revisar los casos no soportados.
- Identificar las firmas de commits y etiquetas que puedan perderse.
- Impedir la publicación ante coincidencias residuales, errores o comprobaciones incompletas dentro del alcance declarado.

### 4. Publicación

La publicación es opcional y requiere una segunda confirmación explícita que indique repositorio, ramas y etiquetas afectadas.

- Comprobar permisos de escritura y posibles restricciones de GitHub (rulesets, branch protection, etc.). No desactivar protecciones automáticamente.
- Volver a consultar todas las referencias relevantes. Si el remoto ha cambiado desde el análisis, abortar y solicitar un nuevo análisis.
- Usar refspecs explícitos y condiciones `--force-with-lease=<ref>:<hash-original>` por referencia. Preferir un push atómico (`--atomic`) y abortar si no es posible garantizar la modalidad aprobada.
- No usar un `push --mirror` indiscriminado ni eliminar referencias no aprobadas.
- Restaurar la configuración del remoto de forma segura si `git-filter-repo` la ha eliminado.
- Verificar las referencias publicadas mediante una descarga nueva e independiente, informando de cualquier error o estado parcial.

## Interfaz propuesta (CLI)

### Comando disponible

El escaneo actual acepta una ruta local a un repositorio Git y lee un secreto por línea desde stdin protegido. Use un pipe o un archivo privado; la entrada directa desde una terminal se rechaza para evitar mostrar el secreto en pantalla.

```bash
go run ./cmd/git-secret-cleaner scan --repo /ruta/local/al-repositorio --secret-stdin < /ruta/privada/secretos.txt
```

Para reescribir un secreto, la CLI crea una salida bare nueva y sustituye las coincidencias por `***REMOVED***` por defecto. `--output` debe ser una ruta nueva fuera del repositorio de origen. El origen no se modifica, no se contacta ningún remoto y los cambios sin commit del árbol de trabajo no se copian. Para eliminar una ruta histórica en lugar de sustituir texto, use `--remove-file`:

```bash
go run ./cmd/git-secret-cleaner clean --repo /ruta/local/al-repositorio --output /ruta/nueva/repo-limpio.git --secret-stdin < /ruta/privada/secretos.txt

go run ./cmd/git-secret-cleaner clean --repo /ruta/local/al-repositorio --output /ruta/nueva/repo-limpio.git --secret-stdin --remove-file config/credentials.json < /ruta/privada/secretos.txt
```

El informe JSON no contiene los valores secretos. `clean` verifica la salida y el proceso termina con código `0` si la reescritura queda verificada o `2` si ocurre un error, queda un residuo o el análisis está incompleto. Los límites de tamaño y los repositorios shallow o promisor se reportan como incompletos; un análisis incompleto nunca equivale a un resultado limpio. Las coincidencias en nombres de referencias se marcan como no soportadas e indican que hay que renombrar la referencia antes de reescribir. La versión actual solo acepta repositorios SHA-1; no conserva firmas criptográficas de commits/tags que cambian y falla de forma segura ante refs de reemplazo/notas, mergetags, enlaces simbólicos con coincidencias u otros casos no soportados.

### Guía rápida de uso

Ejecute los comandos desde Bash, con `REPO` apuntando a un repositorio local y `OUTPUT` a una ruta nueva fuera de él. `read -s` oculta el secreto y el here-string lo entrega por stdin, no como argumento. No active `set -x`: el trazado del shell puede mostrar expansiones de variables.

1. **Buscar el secreto.** El código `1` significa que se encontraron coincidencias; `0` significa que el escaneo terminó limpio y `2` que no pudo completarse.

   ```bash
   REPO=/ruta/local/al-repositorio
   read -r -s -p 'Secreto: ' SECRET
   printf '\n'
   go run ./cmd/git-secret-cleaner scan --repo "$REPO" --secret-stdin <<< "$SECRET"
   scan_status=$?
   unset SECRET
   ```

2. **Elegir cómo sanear.** Para sustituir todas las coincidencias admitidas por `***REMOVED***`, cree una salida bare aislada:

   ```bash
   OUTPUT=/ruta/nueva/repo-limpio.git
   read -r -s -p 'Secreto: ' SECRET
   printf '\n'
   go run ./cmd/git-secret-cleaner clean --repo "$REPO" --output "$OUTPUT" --secret-stdin <<< "$SECRET"
   clean_status=$?
   unset SECRET
   ```

   Para borrar un archivo de todas sus versiones históricas, sustituya el comando anterior por este (no combine `--remove-file` con `--replacement`):

   ```bash
   read -r -s -p 'Secreto: ' SECRET
   printf '\n'
   go run ./cmd/git-secret-cleaner clean --repo "$REPO" --output "$OUTPUT" --secret-stdin --remove-file config/credentials.json <<< "$SECRET"
   clean_status=$?
   unset SECRET
   ```

3. **Comprobar el resultado local.** `clean` solo devuelve éxito tras un escaneo residual y `git fsck`; el repositorio de origen permanece intacto y no se hace ningún `push`.

   ```bash
   git --git-dir "$OUTPUT" for-each-ref --format='%(refname) %(objectname)'
   ```

### Interfaz prevista (aún no implementada)

```bash
# Analizar un repositorio. Solicita el secreto sin eco.
git-secret-cleaner scan --repo git@github.com:org/proyecto.git

# Analizar y simular una limpieza local, sin publicar.
git-secret-cleaner clean --repo git@github.com:org/proyecto.git --dry-run

# Limpiar una copia aislada y solicitar confirmación para publicar.
git-secret-cleaner clean --repo git@github.com:org/proyecto.git --push

# Eliminar un archivo completo del historial.
git-secret-cleaner clean --repo git@github.com:org/proyecto.git \
  --remove-file config/credentials.json --push
```

| Parámetro | Descripción |
| --- | --- |
| `--repo` | URL del repositorio (obligatorio). |
| `--dry-run` | Genera el resultado en una copia temporal y muestra el impacto sin publicar. |
| `--push` | Habilita la publicación únicamente tras confirmación. Incompatible con `--dry-run`. |
| `--remove-file` | Ruta histórica a eliminar; repetible. |
| `--replacement` | Texto público de sustitución; por defecto `***REMOVED***`. |
| `--secret-stdin` | Lee un secreto desde stdin para automatización; no admite publicación sin un canal separado de confirmación. |
| `--report` | Ruta del informe sanitizado. |
| `--format` | Formato del informe: `json` o `markdown`. |

La CLI actual no publica cambios remotos ni ofrece entrada interactiva oculta; solo acepta rutas locales y stdin protegido. No se admite `--secret <valor>` para evitar su exposición en el historial del shell o la lista de procesos.

## Arquitectura propuesta

Aplicación local escrita en **Go**, con una CLI como interfaz inicial. El núcleo deberá poder reutilizarse posteriormente desde una GUI de escritorio, sin trasladar los secretos a un servicio remoto.

| Componente | Responsabilidad |
| --- | --- |
| CLI | Entrada segura, opciones, confirmaciones y progreso. |
| GitHub client | Consultas de metadatos y restricciones cuando estén disponibles. |
| Git client | Clonado, lectura de objetos, referencias y publicación. |
| Scanner | Detección literal y asociación de hallazgos con commits y refs. |
| Rewriter | Reescritura local de historial con primitivas de `go-git`. |
| Verifier | Comprobación de contenido, integridad y alcance. |
| Publisher | Publicación controlada y detección de concurrencia. |
| Reporter | Informes sanitizados y resultados por referencia. |
| Workspace | Aislamiento y limpieza de archivos temporales. |

```text
git-secret-cleaner/
├── cmd/
│   └── git-secret-cleaner/
│       └── main.go
├── internal/
│   ├── cli/
│   ├── github/
│   ├── git/
│   ├── scanner/
│   ├── rewriter/
│   ├── verifier/
│   ├── publisher/
│   ├── reporter/
│   └── workspace/
├── testdata/
├── go.mod
├── go.sum
└── README.md
```

### Tecnologías y requisitos previstos

- Go y su biblioteca estándar (`os/exec`, `context`, `io`, `encoding/json`).
- Git CLI para el escáner actual y las comprobaciones de integridad del repositorio.
- `go-git` v5.19.4 como biblioteca base para la reescritura local de árboles, commits, tags y refs; requiere Go 1.26.0 o posterior.
- Cobra (opcional) para la CLI; `golang.org/x/term` sería necesario para añadir entrada interactiva oculta.
- GitHub REST API, opcional para consultar información complementaria.
- Compatibilidad objetivo: Linux, macOS y Windows.

**Decisión del rewriter:** el usuario eligió `go-git` como base nativa en Go. No es un filtro histórico de alto nivel: la aplicación construye y prueba la transformación de árboles, commits, tags y refs. `git-filter-repo` podría empaquetarse como un script Python para evitar instalar su ejecutable por separado, pero se descarta para esta ruta. El escáner y `git fsck` aún usan Git CLI; la salida local no se publica.

## Seguridad y privacidad

- Procesamiento local, sin telemetría ni almacenamiento persistente de secretos por defecto.
- No pasar secretos mediante argumentos de procesos, variables de entorno ni URLs.
- No incluir secretos en logs, informes, errores, nombres de rutas expuestos o salidas de Git; sanitizar todas las salidas antes de mostrarlas.
- Ejecutar comandos con argumentos estructurados mediante `exec.CommandContext`, sin shell ni evaluación de código proporcionado por el usuario.
- Restringir protocolos y hosts Git a los autorizados; no ejecutar hooks, scripts ni código descargado del repositorio.
- Crear temporales con acceso exclusivo al usuario y eliminarlos en éxito, error y cancelación. Advertir que su eliminación no garantiza borrado físico seguro en SSD o sistemas con snapshots; recomendar almacenamiento cifrado.
- No crear copias de seguridad persistentes por defecto. Si se solicita una, debe quedar cifrada, con acceso restringido y marcada como contaminada.
- No guardar credenciales de GitHub en la configuración de la aplicación. Utilizar permisos mínimos.
- No realizar cambios en repositorios sin autorización del propietario o administrador responsable.

## Limitaciones

El saneamiento de las referencias publicables no garantiza la desaparición universal del secreto. Pueden conservarse copias en forks, clones, cachés, referencias internas de pull requests, objetos no alcanzables en el servidor, Git LFS, artefactos de CI, releases y otros sistemas externos.

El MVP no elimina automáticamente esos elementos, ni transforma secretos codificados, comprimidos, fragmentados o cifrados. Los binarios, nombres de archivo y metadatos especiales que contengan el secreto se señalan como casos no soportados y deben resolverse antes de publicar una limpieza completa. Los valores que no se han proporcionado no se detectan automáticamente.

Tras publicar, coordinar la limpieza o reclonado de las copias de los colaboradores y revisar las pull requests afectadas. Contactar con GitHub Support o con el administrador de GitHub Enterprise para referencias internas o cachés cuando proceda. La eliminación de objetos antiguos en el servidor depende de GitHub y no puede garantizarse mediante un push.

## Pruebas y criterios de aceptación

- [ ] Detectar un secreto añadido y posteriormente eliminado en la rama principal.
- [ ] Detectar secretos que solo existan en una rama secundaria, una etiqueta o un mensaje de commit.
- [ ] Sustituir todas las coincidencias admitidas sin alterar contenido ajeno a la operación.
- [ ] Detectar casos no soportados y no publicar si quedan hallazgos residuales.
- [ ] No modificar el remoto durante `scan` o `--dry-run`.
- [ ] Bloquear la publicación si el remoto cambia después de la simulación o si no se recibe confirmación.
- [ ] Gestionar errores de autenticación, permisos, protección de ramas y cancelaciones.
- [ ] Verificar que secretos de prueba no aparecen en argumentos, logs ni informes.
- [ ] Limpiar los temporales y mantener aislados los repositorios originales.
- [ ] Probar con repositorios de prueba locales y un remoto desechable antes de usar repositorios reales.

## Roadmap

- **MVP local inicial:** CLI, coincidencia literal, análisis de ramas y etiquetas, reescritura local en copia aislada, verificación e informes. No incluye publicación remota.
- **Etapa posterior:** publicación explícita y protegida, solo después de completar y verificar el flujo local.
- **V2:** secretos multilínea, soporte ampliado de binarios y metadatos, integración con Gitleaks para detección automática y tratamiento explícito de variantes codificadas.
- **V3:** interfaz gráfica de escritorio, selección interactiva de hallazgos, integración con GitHub Secret Scanning y gestión de varios repositorios.

## Referencias

- [GitHub: eliminación de datos confidenciales de un repositorio](https://docs.github.com/es/authentication/keeping-your-account-and-data-secure/removing-sensitive-data-from-a-repository)
- [git-filter-repo: documentación oficial](https://github.com/newren/git-filter-repo/blob/main/Documentation/git-filter-repo.txt)
- [Git: documentación de git push](https://git-scm.com/docs/git-push)
- [Gitleaks](https://github.com/gitleaks/gitleaks)

## Licencia

Pendiente de definir.
