# Git Secret Cleaner

> Estado: MVP local en desarrollo. `scan` y `clean` operan sobre repositorios locales; `clean` genera un espejo bare verificado en una ruta nueva y no modifica el original. La publicación remota queda fuera del MVP inicial.

## Descripción

Esta sección describe la visión del producto completo. El MVP actual trabaja solo con rutas locales y no publica cambios en GitHub.

Git Secret Cleaner es una aplicación local que permite eliminar información sensible del historial de un repositorio GitHub o GitHub Enterprise. A partir de la URL del repositorio y uno o varios secretos introducidos por el usuario, identifica sus apariciones, reescribe los commits afectados y permite publicar el historial saneado en el repositorio remoto.

El objetivo es eliminar el valor comprometido sin borrar innecesariamente los archivos ni perder sus cambios legítimos. En el MVP actual, la herramienta produce una salida local aislada, conserva intacto el repositorio de origen y no modifica ningún remoto; la publicación se plantea para una etapa posterior.

> **Importante:** eliminar un secreto de Git no lo invalida. Revoca o rota las credenciales comprometidas antes de iniciar la limpieza. Reescribir el historial cambia los hashes de los commits afectados y de sus descendientes, y puede invalidar firmas y afectar a pull requests.

## Funcionalidades

### Disponible en el MVP local

- Leer un repositorio **local** y uno o varios secretos de una línea desde stdin protegido; no acepta `--secret <valor>` ni lee directamente de una terminal.
- Buscar coincidencias literales, sensibles a mayúsculas/minúsculas, en objetos alcanzables, mensajes de commits y tags y nombres de refs.
- Informar refs, rutas, IDs de objetos y conteos sin incluir los valores secretos; la asociación con commits se muestra cuando puede determinarse.
- Marcar hallazgos en metadatos no reescribibles como no soportados e indicar qué acción manual se requiere.
- Sustituir secretos admitidos por `***REMOVED***` (o por una sustitución de una línea que no contenga el secreto), o quitar rutas históricas seleccionadas.
- Crear una salida bare nueva y aislada, preservar el repositorio de origen y las refs locales admitidas, volver a escanear y ejecutar `git fsck` antes de finalizar.
- Rechazar análisis incompletos o historiales con casos no soportados; no publica cambios remotos.

El reporte actual es JSON. Para detalles y ejemplos, consulte la [guía de uso](#guía-rápida-de-uso).

### Planificado, todavía no implementado

- Aceptar URLs HTTPS/SSH de GitHub o GitHub Enterprise y administrar autenticación remota.
- Clonar y analizar repositorios remotos y detectar cambios concurrentes en el servidor.
- Publicar cambios con confirmación explícita, proteger refs remotas y verificar la publicación.
- Generar informes Markdown, simulaciones de impacto antes de la reescritura y otros formatos.

## Flujo de trabajo objetivo (futuras versiones)

El flujo siguiente incluye clonación remota y publicación; todavía no está implementado en el MVP local.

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

### 1. Análisis remoto (futura etapa)

- Validar la URL, el servidor autorizado, la conectividad y la disponibilidad de las dependencias.
- Crear un clon espejo nuevo en un directorio temporal con permisos restrictivos.
- Registrar las referencias remotas y sus hashes originales para detectar cambios concurrentes.
- Recorrer los objetos alcanzables desde las referencias descargadas, deduplicando blobs por hash cuando sea posible.
- Buscar coincidencias en contenido textual y mensajes. Identificar las referencias y commits relacionados con cada hallazgo.
- Señalar coincidencias en binarios, rutas, metadatos u otros objetos que el motor no pueda sanear. Informar de referencias inaccesibles y análisis incompletos.

### 2. Limpieza local (implementada en el MVP)

La implementación actual utiliza las primitivas de `go-git` para crear un repositorio bare nuevo y reescribir en él los objetos y refs locales. **No utiliza `git-filter-repo` ni requiere Python.** La ruta de salida no debe existir y tiene que quedar fuera del repositorio de origen.

- Para sustituir, aplicar coincidencia literal y sensible a mayúsculas/minúsculas sobre blobs de texto y mensajes compatibles. El texto de sustitución no puede contener el secreto original.
- Para eliminar un archivo, quitar las rutas históricas indicadas por el usuario de cada árbol afectado.
- Recalcular los hashes de los objetos y actualizar las refs del repositorio de salida, conservando la topología de commits admitida.
- Las firmas de commits y tags que cambian dejan de ser válidas; el resultado informa cuántas se invalidaron.
- Si una ref, ruta, objeto o tipo de historial no se puede sanear de forma segura, cancelar sin crear la salida final.

La herramienta no toca el repositorio de origen, los cambios sin commit no pasan a la salida y no publica ni actualiza ningún remoto. Para evitar exponer valores, no interpolar secretos en código, argumentos de procesos ni comandos de shell.

### 3. Verificación local (implementada en el MVP)

- Repetir el análisis sobre todas las refs del repositorio local de salida.
- Comprobar la integridad del repositorio mediante `git fsck --full`.
- Comparar las referencias y los cambios de contenido esperados, detectar eliminaciones inesperadas y revisar los casos no soportados.
- Identificar las firmas de commits y etiquetas que puedan perderse.
- No crear la salida final ante coincidencias residuales, errores o comprobaciones incompletas dentro del alcance declarado.

### 4. Publicación remota (fuera del MVP local)

La publicación es opcional y requiere una segunda confirmación explícita que indique repositorio, ramas y etiquetas afectadas.

- Comprobar permisos de escritura y posibles restricciones de GitHub (rulesets, branch protection, etc.). No desactivar protecciones automáticamente.
- Volver a consultar todas las referencias relevantes. Si el remoto ha cambiado desde el análisis, abortar y solicitar un nuevo análisis.
- Usar refspecs explícitos y condiciones `--force-with-lease=<ref>:<hash-original>` por referencia. Preferir un push atómico (`--atomic`) y abortar si no es posible garantizar la modalidad aprobada.
- No usar un `push --mirror` indiscriminado ni eliminar referencias no aprobadas.
- Verificar las referencias publicadas mediante una descarga nueva e independiente, informando de cualquier error o estado parcial.

## Interfaz de línea de comandos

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

La tabla y el árbol siguientes son el diseño objetivo; el MVP implementado se limita a `cmd/git-secret-cleaner`, `internal/scanner`, `internal/rewriter` e `internal/workspace`.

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
- GitHub REST API, para una futura etapa de operaciones remotas.
- Compatibilidad objetivo: Linux, macOS y Windows. La compilación de pruebas para Windows se comprobó; no se ha verificado todavía la ejecución en las tres plataformas.

**Decisión del rewriter:** el usuario eligió `go-git` como base nativa en Go. No es un filtro histórico de alto nivel: la aplicación construye y prueba la transformación de árboles, commits, tags y refs. `git-filter-repo` podría empaquetarse como un script Python para evitar instalar su ejecutable por separado, pero se descarta para esta ruta. El escáner y `git fsck` aún usan Git CLI; la salida local no se publica.

## Seguridad y privacidad

### Controles del MVP local

- Los secretos se leen desde stdin protegido; la CLI no acepta valores secretos como argumentos ni variables de entorno.
- Los informes, rutas, refs y errores expuestos por `scan`/`clean` redactan los valores detectados; hay pruebas de regresión para informes, argumentos rechazados y fallos.
- Los comandos locales se invocan sin shell. El escáner desactiva lazy-fetch para no pedir objetos a un remoto; `clean` no contacta ni modifica remotos.
- `clean` usa una salida nueva y aislada y mantiene intactos los refs y el árbol de trabajo de origen.
- Los workspaces temporales se crean con permisos restrictivos y se limpian en éxito, error y cancelación. Su eliminación no garantiza borrado físico seguro en SSD o sistemas con snapshots; se recomienda almacenamiento cifrado.
- La CLI no guarda credenciales ni envía telemetría.

### Requisitos para futuras funciones remotas

- Restringir protocolos y hosts autorizados; no ejecutar hooks, scripts ni código descargado del repositorio.
- Solicitar autorización explícita y permisos mínimos antes de leer o escribir en GitHub/GitHub Enterprise.
- Si se implementan copias de seguridad, cifrarlas, restringir su acceso y marcarlas como contaminadas.

## Limitaciones

El saneamiento de las referencias publicables no garantiza la desaparición universal del secreto. Pueden conservarse copias en forks, clones, cachés, referencias internas de pull requests, objetos no alcanzables en el servidor, Git LFS, artefactos de CI, releases y otros sistemas externos.

El MVP no elimina automáticamente esos elementos, ni transforma secretos codificados, comprimidos, fragmentados o cifrados. Los binarios, nombres de archivo y metadatos especiales que contengan el secreto se señalan como casos no soportados y deben resolverse antes de publicar una limpieza completa. Los valores que no se han proporcionado no se detectan automáticamente.

Tras publicar, coordinar la limpieza o reclonado de las copias de los colaboradores y revisar las pull requests afectadas. Contactar con GitHub Support o con el administrador de GitHub Enterprise para referencias internas o cachés cuando proceda. La eliminación de objetos antiguos en el servidor depende de GitHub y no puede garantizarse mediante un push.

## Pruebas y alcance verificado

### Cubierto por pruebas del MVP local

- Escaneo de blobs históricos, mensajes de commits/tags, refs secundarios, nombres de rutas, detached `HEAD` y symbolic `HEAD` unborn.
- Redacción de secretos en informes y errores, y rechazo de argumentos/entrada interactiva que podrían exponer valores.
- Reemplazo literal y eliminación de rutas históricas, incluida la reescritura de ramas, tags anotados y merges admitidos.
- Conservación del origen, ausencia del secreto en todos los objetos de salida, escaneo residual, `git fsck`, cancelación y limpieza del workspace.
- Casos incompletos o no soportados y límites de tamaño con resultado de fallo seguro.

Los comandos ejecutados para la suite son `go test ./... -count=1` y `go vet ./...`. Se comprobó compilación cruzada de los paquetes para Windows; todavía no hay una matriz de ejecución en Linux, macOS y Windows.

### Pendiente para la etapa de publicación remota

- Autenticación, permisos, protección de ramas, conflictos por cambios concurrentes y `force-with-lease`.
- Verificación de refs en GitHub/GitHub Enterprise y pruebas contra un remoto desechable.

## Roadmap

- **MVP local inicial:** CLI, coincidencia literal, análisis de ramas y etiquetas, reescritura local en copia aislada, verificación e informes. No incluye publicación remota.
- **Etapa posterior:** publicación explícita y protegida, solo después de completar y verificar el flujo local.
- **V2:** secretos multilínea, soporte ampliado de binarios y metadatos, integración con Gitleaks para detección automática y tratamiento explícito de variantes codificadas.
- **V3:** interfaz gráfica de escritorio, selección interactiva de hallazgos, integración con GitHub Secret Scanning y gestión de varios repositorios.

## Referencias

- [GitHub: eliminación de datos confidenciales de un repositorio](https://docs.github.com/es/authentication/keeping-your-account-and-data-secure/removing-sensitive-data-from-a-repository)
- [git-filter-repo: alternativa evaluada, no utilizada](https://github.com/newren/git-filter-repo/blob/main/Documentation/git-filter-repo.txt)
- [Git: documentación de git push](https://git-scm.com/docs/git-push)
- [Gitleaks](https://github.com/gitleaks/gitleaks)

## Licencia

Pendiente de definir.
