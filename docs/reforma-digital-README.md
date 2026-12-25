# transparencia-cli y la reutilización de los datos del Portal de la Transparencia

## Finalidad

`transparencia-cli` es una herramienta de línea de comandos y un servidor MCP de solo lectura
para consultar cuatro categorías de publicidad activa del Portal de la Transparencia de la
Administración General del Estado, a partir de las exportaciones de su propio buscador.

## Condiciones de reutilización

- Origen de los datos: Portal de la Transparencia de la Administración General del Estado
- Condiciones: <https://transparencia.gob.es/utilidades/aviso-legal/reutilizacion>
- Se permite la reutilización con fines comerciales y no comerciales, incluida la
  transformación, si se cita la fuente y no se desnaturaliza la información.
- El Portal no participa en este proyecto, ni lo patrocina ni lo apoya.

## Consultas disponibles

- `salaries`: retribuciones brutas anuales de los altos cargos, por puesto y sin nombres.
- `agreements`: convenios y encomiendas de gestión, vigentes o no.
- `revolving-door`: autorizaciones de actividad privada tras el cese.
- `severance`: indemnizaciones percibidas tras el cese.
- `categories` y `ministries`: totales actuales y valores del filtro por departamento.

## Advertencias sobre los datos

- **Límite de 2.000 filas**: el Portal recorta sin avisar las exportaciones más largas. La
  herramienta lee antes el total real y lo devuelve en `portal_total`, junto con
  `exported_rows` y `truncated`. Un resultado con `truncated: true` está incompleto y no
  sirve para contar, sumar ni ordenar. Conviene acotar por departamento, año o vigencia.
- **Búsqueda por texto**: en retribuciones se consultan todos los años por separado. En
  convenios puede intervenir el buscador del Portal, que no siempre localiza todas las filas.
- **Filtro por departamento**: abarca los departamentos actuales y sus antecesores, pero
  omite los pocos registros que no pertenecen a ninguno de ellos.
- **Retribuciones**: el texto del puesto indica si el importe corresponde a parte del año.
- **Valores ausentes o ilegibles**: se devuelven como `null`, nunca como cero.
- **Categorías excluidas**: contratos y subvenciones, que cuentan con fuentes propias, y
  compatibilidades y bienes inmuebles, cuya cobertura completa no se puede garantizar.

## Uso responsable

Los datos se publican para el control de la actividad pública. La herramienta no cruza
categorías por persona, y no debe emplearse para elaborar perfiles individuales. Las
respuestas se conservan en memoria durante 30 minutos y no se escribe nada en disco.

La variable `TRANSPARENCIA_BASE_URL` solo admite direcciones de bucle local para pruebas.

## Licencia del software

El código se distribuye bajo licencia MIT. Esta licencia no modifica las condiciones de
reutilización de los datos. No es un producto oficial de la Administración.
