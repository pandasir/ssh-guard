## ADDED Requirements

### Requirement: Balanced three-card installation notes grid and synchronized Chinese copy
The product homepage SHALL render the three installation note cards (macOS, Linux, and local data location) in a balanced three-column layout on wide desktop viewports without an orphaned half-row, and SHALL keep static Chinese HTML fallback copy aligned with the `zh` i18n catalog.

#### Scenario: Wide desktop viewport renders three installation note cards in one row
- **WHEN** a visitor views the download guidance section on a desktop viewport
- **THEN** the three installation note cards SHALL align across three balanced columns without leaving an empty trailing grid cell

#### Scenario: Static HTML and Chinese i18n catalog stay consistent
- **WHEN** the homepage loads in Chinese before or after client-side i18n hydration
- **THEN** `hero.platform` and `faq.a6` SHALL display identical punctuation and sentence order
