# Material 3 Expressive (M3E) Design Playbook — Ponify (`app-linux`)

> Справочник официальных гайдлайнов Google Material 3 Expressive и прикладной чеклист для проекта Ponify (`Compose Multiplatform 1.13.0`, `MaterialExpressiveTheme`).

---

## Часть I. Официальные гайдлайны Material 3 Expressive

### 1. Expressive Shapes & Shape Morphing

M3 Expressive расширяет 5-ступенчатую шкалу скруглений M3, превращая форму в активный инструмент иерархии, группировки и обратной связи.

1. **Расширенная шкала скруглений (`Shapes`)**:
   - `extraSmall` (`4.dp`) — чипы, меню, подсказки.
   - `small` (`8.dp`) — внутренние углы сгруппированных элементов, компактные карточки.
   - `medium` (`12.dp`–`16.dp`) — обложки, медиа-превью.
   - `large` (`16.dp`–`20.dp`) — одиночные строки списков, карточки.
   - `largeIncreased` (`20.dp`), `extraLarge` (`24.dp`–`28.dp`) — hero-карточки, листы, диалоги.
   - `extraLargeIncreased` (`32.dp`), `extraExtraLarge` (`48.dp`) — плавающие панели, капсулы, большие контейнеры.
2. **Expressive Polygons (`MaterialShapes`)**:
   - Органические многоугольники (`Cookie4Sided`, `Cookie9Sided`, `Clover8Leaf`, `SoftBurst`) применяются для акцентирования ключевых состояний (пустые экраны, аватары, бейджи, фокусные контейнеры), без перегрузки ими каждого элемента.
3. **Grouped List Shape Pattern (сгруппированные списки)**:
   - Вместо разделителей (`HorizontalDivider`) элементы одной группы разделяются зазором `2.dp` (`Arrangement.spacedBy(2.dp)`).
   - Внешние углы первого и последнего элемента группы — крупные (`20.dp`), смежные внутренние углы — малые (`8.dp`).
   - Одиночный элемент (`count == 1`) или выделенный/активный элемент (`isCurrent`) получает полные внешние углы (`20.dp` со всех сторон), чтобы визуально отделяться.
   - Переходы углов (например, смена `isCurrent` или Play/Pause `12.dp` ↔ `20.dp` / `28.dp` ↔ `44.dp`) анимируются через `animateDpAsState(..., MaterialTheme.motionScheme.fastSpatialSpec())`.
4. **Shape Morphing при нажатии (`ButtonDefaults.shapes()` / `ButtonGroupDefaults`)**:
   - Кнопки в M3E меняют скругление при `pressed` / `checked`, давая тактильный отклик без смещения макета.
   - Связанные группы кнопок (`Connected Button Group`) используют зазор `ButtonGroupDefaults.ConnectedSpaceBetween` (`2.dp`) и асимметричные формы (`connectedLeadingButtonShapes()`, `connectedTrailingButtonShapes()`).

---

### 2. Emphasized Typography & Variable Font Axes

M3 Expressive удваивает типографическую шкалу: к 15 базовым стилям добавляются 15 `*Emphasized` стилей для эмоциональных акцентов и заголовков.

1. **Шкала `*Emphasized`**:
   - Используется для заголовков экранов (`headlineMediumEmphasized`, `headlineSmallEmphasized`), hero-блоков (`displaySmallEmphasized`), заголовков секций (`titleMediumEmphasized`), названий в плеере и брендинга (`labelLargeEmphasized`).
   - Базовые стили (`bodyLarge`, `bodyMedium`, `labelMedium`) остаются для основного контента, обеспечивая контраст и читаемость.
2. **Оси вариативных шрифтов (Roboto Flex)**:
   - `opsz` (Optical Size): адаптирует толщину штрихов и апертуру под кегль (`12f` для `label*`, `16f` для `body*`/`title*`, `36f` для `display*`/`headline*`).
   - `wght` (Weight): `300..800` для иерархии без смены гарнитуры.
   - `GRAD` (Grade): изменяет визуальную насыщенность **без изменения ширины глифов** (идеально для состояния `selected` / `hover` в табах, чипах и навигации — убирает «дрожание» текста).
   - `ROND` (Roundness): смягчение концевых элементов (при наличии в шрифте).
   - `tnum` (Tabular Figures, `fontFeatureSettings = "tnum"`): моноширинные цифры **обязательны** для таймеров, длительности треков (`3:42`), прогресса скачивания (`12/40`), счётчиков (`cursor`, `pendingOps`, `tracks`, `wanted`), чтобы цифры не прыгали при обновлении каждую секунду.
3. **Запрет скачков ширины при смене состояния**:
   - Не переключать `FontWeight.Normal`/`Medium` ↔ `FontWeight.Bold` у элементов с динамическим состоянием (табы навигации, `FilterChip`) без фиксации ширины или использования `GRAD`/цвета/подчёркивания.

---

### 3. Spatial vs Effects Motion Physics (`MotionScheme.expressive()`)

M3 Expressive разделяет всю физику движения на два класса spring-анимаций:

1. **Spatial (`*SpatialSpec`)** — движение, размер, скругления, масштаб, позиционирование (допускает лёгкий пружинный overshoot):
   - `fastSpatialSpec()` — микро-взаимодействия: press-scale (`0.97f`), морфинг углов кнопок/строк, появление мини-элементов.
   - `defaultSpatialSpec()` — переходы экранов (`scaleIn(0.97f)`), раскрытие баннеров (`expandVertically`), масштаб активной строки текста песни.
   - `slowSpatialSpec()` — крупные сдвиги (`slideInVertically` полноэкранных оверлеев вроде текста песен).
2. **Effects (`*EffectsSpec`)** — цвет, прозрачность, state layers (строго без overshoot, critically damped):
   - `fastEffectsSpec()` — исчезновение (`fadeOut`), анимация цвета контейнеров/иконок (`animateColorAsState`) в навигации, чипах, кнопках Shuffle/Repeat и карточках пресетов.
   - `defaultEffectsSpec()` — плавное появление (`fadeIn`) экранов и баннеров.
3. **Композиция переходов**:
   - Навигация между экранами: `AnimatedContent` с `fadeIn(defaultEffectsSpec()) + scaleIn(0.97f, defaultSpatialSpec())` при входе и `fadeOut(fastEffectsSpec())` при выходе.
   - Появление/скрытие условных панелей (`MiniPlayer`, `DownloadBanner`, `ActionNoticeBanner`): `AnimatedVisibility` вместо резкого `if (...)`.

---

### 4. Tonal Surface Hierarchy & State Layers

В M3 Expressive глубина строится тональными слоями (`surface*`), а не тенями:

1. **Иерархия поверхностей**:
   - `surface` / `surfaceDim` — базовый фон экрана (чистый `#000000` в AMOLED).
   - `surfaceContainerLow` — сгруппированные строки треков, карточки настроек, боковая панель `PonifyRail`.
   - `surfaceContainer` — вложенные информационные блоки, стандартные контейнеры.
   - `surfaceContainerHigh` — поля поиска (`PonifySearchField`), плавающая панель навигации (`PonifyBottomBar`), диалоги, неактивные пилюли (`surfaceVariant` заменяется на `surfaceContainerHigh` для лучшей тональной согласованности).
   - `surfaceContainerHighest` — заглушки обложек, трек прогресс-баров, выбранные/акцентные подложки.
2. **Акцентные контейнеры**:
   - `primaryContainer` / `onPrimaryContainer` — Hero-карточка, MiniPlayer, экран Now Playing, активный прогресс.
   - `secondaryContainer` / `onSecondaryContainer` — активные пункты навигации, текущий играющий трек, баннер загрузок.
   - Избегать жёстких рамок (`Modifier.border(2.5.dp, ...)`) там, где достаточно тонального контейнера (`primaryContainer` / `surfaceContainerHighest`) + анимированного бейджа/иконки.
3. **Контрастность**:
   - Все пары `on* / *` должны соответствовать WCAG AA (≥ 4.5:1 для текста, ≥ 3:1 для графики/контуров).

---

### 5. Expressive Components & Micro-Details

1. **Wavy Progress & Sliders**:
   - `LinearWavyProgressIndicator` для живого прогресса (плеер, загрузки, прогресс альбома). В плеере амплитуда волны плавно анимируется (`1f` при воспроизведении → `0f` на паузе через `animateFloatAsState`).
   - `WavySlider` (или интерактивный wavy-seek) для полноэкранного плеера — прямая связь между волной и активным воспроизведением.
2. **Floating Pill Navigation Bar**:
   - Парящая капсула (`RoundedCornerShape(32.dp)`) с отступами от краёв экрана, цвет `surfaceContainerHigh`, единый стиль для всех пунктов (`PonifyNavItem` с переключением filled/outlined иконок).
3. **Единообразие иконографии и полей ввода**:
   - Везде использовать `Icons.Rounded.*` (включая `Icons.Rounded.FavoriteBorder` вместо `Icons.Default.FavoriteBorder`).
   - Унифицировать все поисковые строки через единый компонент `PonifySearchField`.
   - Тактильный press-scale (`0.97f` с `fastSpatialSpec()`) на интерактивных строках и карточках.

---

## Часть II. Прикладной чеклист по `app-linux` (Ponify)

| Категория | Что проверяем / внедряем | Целевые файлы |
|---|---|---|
| **Grouped Lists** | Хелпер `ponifyGroupedRowShape(index, count, isCurrent)` (`20.dp` внешние, `8.dp` внутренние, `animateDpAsState` с `fastSpatialSpec()`); `spacedBy(2.dp)` | `PonifyComponents.kt`, `PonifyScreens.kt` (`Home`, `Search`, `Library`, `Liked`, `AlbumDetail`, `LocalAlbum`, `Settings`) |
| **Connected Buttons & Morph** | `ButtonGroupDefaults.ConnectedSpaceBetween` + `connectedLeadingButtonShapes()` / `connectedTrailingButtonShapes()` в `PonifyPlayShuffleButtons`; `ButtonDefaults.shapes()` на кнопках действий | `PonifyComponents.kt`, `PonifyScreens.kt` (`Albums`, `AlbumDetail`, `Sync`) |
| **Typography & `tnum`** | `fontFeatureSettings = "tnum"` на всех длительностях, счётчиках и таймерах; `*Emphasized` в `PonifyMiniPlayer`, `PonifySectionTitle`, `PonifyNowPlayingScreen`; убрать скачки ширины от `FontWeight.Bold` в `PonifyNavItem` и `FilterChip` | `PonifyComponents.kt`, `PonifyScreens.kt`, `PonifyLyricsView.kt` |
| **Motion Physics** | `AnimatedContent` в `PonifyShell`; `AnimatedVisibility` для `PonifyMiniPlayer`, `PonifyDownloadBanner`, `ActionNoticeBanner`; press-scale `0.97f` на `PonifyTrackRow`, `QuickLink`, `PonifyAlbumGridCard`; `animateColorAsState` с `fastEffectsSpec()` | `PonifyComponents.kt`, `PonifyScreens.kt` |
| **Surfaces & Wavy** | `surfaceVariant` → `surfaceContainerHigh`; тональный контейнер + бейдж вместо жёсткого `border(2.5.dp)` в `PonifyAppearanceScreen`; `LinearWavyProgressIndicator` + `WavySlider` (амплитуда по `isPlaying`); парящий `PonifyBottomBar`; `Icons.Rounded.FavoriteBorder` и `PonifySearchField` в `PonifyLikedScreen` | `PonifyComponents.kt`, `PonifyScreens.kt` |
