# ⚡ OpenWrtHub: Cyberpunk / Hacker Style Guide

Esta guía documenta la estética, diseño del layout y lenguaje visual implementado para el dashboard del OpenWrtHub (Analógica de Omada) de manera que se eviten activamente los clichés del diseño *"Modern SaaS"*.

## 1. Topología y Filosofía ("Anti-Safe Harbor")
El dashboard abandona totalmente el uso de plantillas típicas (las llamadas "Bento Grids" estructuradas con bordes curvos suaves de 8px-16px, y fondos con efecto 'Glassmorphism'). En su lugar se utiliza un esquema **"Neo-Brutalista de Alta Intensidad"**:
- **Densidad de datos (Data-First):** Se prioriza la visualización cruda de los monitores SVG y el texto en gran tamaño frente un padding generoso.
- **Topología de Tensión Asimétrica:** Todo está basado en rectángulos perfectos con cortes de cincel tipo chamfer (`.clip-chamfer` clip paths).
- **El Baneo del Púrpura:** De acuerdo a nuestras reglas de estética, el púrpura cliché "tecnológico" de IA ha sido prohibido. Todo el diseño orbita el negro Vantablack puro, el verde Neón clásico tipo consola CRT, y los naranjas/rojos para advertencias severas.

## 2. Paleta de Colores (Theme Tokens)
La paleta se encuentra configurada vía variables CSS en `globals.css` integradas fluidamente con **Tailwind CSS v4**:

- **Fondo Base (`--color-base`):** `#050505` (Vantablack / Pitch Black puro)
- **Fondo Paneles (`--color-panel`):** `#0a0a0a` a `#111111` (Negro asfalto crudo)
- **Acento Primario (`--color-neon-green`):** `#00ff41` (Terminal Green)
- **Acento Peligro/Critico (`--color-neon-red`):** `#ff003c` (Cyberpunk Crimson)
- **Acento Precaución (`--color-neon-amber`):** `#ff9100` (Signal Orange)
- **Texto Principal (`--color-text`):** `#e0e0e0`
- **Texto Apagado (`--color-muted`):** `#555555`

## 3. Topografía
Se aplican combinaciones de impacto sin sacrificar legibilidad analítica:
- **`--font-mono` (Letra principal en Data):** *JetBrains Mono / Fira Code / Courier New*
- **`--font-sans` (Apoyo secundario):** *Inter* o system sans serif
- Todos los títulos o cabeceras utilizan `Uppercase` con tracking espaciado amplio, p.e. `tracking-widest` para emular outputs de terminal.
- El body principal usa `--font-mono` para darle el aspecto de consola hacker en todo el entorno.

## 4. Efectos & Componentes "Hacker"
Todos los componentes han sido reconstruidos custom para eliminar el uso de librerías como *shadcn*.

### 4.1. Bordes Crudos
- No usar `rounded-md` o similar a menos que sea un punto de pulsación diminuto.
- Se prefiere `0px border radius` (Esquinas completamente cortantes).
- Uso de `clip-chamfer` para generar polígonos recortados de 10px en las esquinas que den esa sensación de UI Sci-Fi paramilitar o corporación distópica.

### 4.2. Scanlines y Texturas Grills
- Se hace overriding del `body` en CSS base usando `repeating-linear-gradient` para trazar finas líneas de escaneo sobre todo el body transparentes `rgba(0,0,0,0.25)` cada `4px`.
- Se incorporan grids matemáticos de SVG dentro de las gráficas (`MetricHacker`) usando stroke fino en los recuadros.

### 4.3 Microinteracciones "React/Glow"
- **Sombras Textuales:** `.neon-text-green` genera `text-shadow` agresivo simulando una terminal crt que brilla.
- **Bordes Activos:** Hover elements obtienen el borde activando las clases neón con transiciones agudas.
- **Efectos de Anomalia Corta:** Puntos críticos tienen una clase custom CSS llamada `.glitch-anim` que desplaza (mediante skew/translate) de forma imperceptible pero irregular (tipo `clip` damage) las leyendas de advertencia para simular estática digital.

### 4.4 Dashboards Analógicos (SVGs Crudos)
- Ningún chart es importado de `Recharts` o `Chart.js` para mantener los SVGs sueltos y controlables.
- Paths dibujados nativos para crear lineas de pulso llenas con sombras SVG drop-shadow duras y background strokes de cuadrículas verdes.
