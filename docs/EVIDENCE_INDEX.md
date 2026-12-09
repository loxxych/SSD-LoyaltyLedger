# Индекс свидетельств

## Рассматриваемая версия

База: `5a1c39a32c87facfe8665b92bf5a5be18012c7b5`. Результаты M1 получены на изменённом рабочем дереве `ci/m1-security-checks`. Это локальные запуски, не GitHub Actions. Нового commit для них не заявлено. Состав исходников и версии инструментов записаны отдельно для [тестов](../evidence/m1/tests/metadata.json), [SAST](../evidence/m1/sast/metadata.json) и [секретов](../evidence/m1/secrets/metadata.json); рядом находятся SHA-256 manifests. [SOURCE_VERIFICATION.json](../evidence/m1/SOURCE_VERIFICATION.json) сопоставляет проверенный код с выдаваемыми файлами после оформления документации.

Стенд: Linux, Go 1.26.0, PostgreSQL 17.12. Контейнерный образ не собирался; image ID/digest отсутствует. Общая сводка — [VERIFICATION](VERIFICATION.md), разбор сигналов — [FINDINGS_REGISTER](FINDINGS_REGISTER.md), командное решение — [RELEASE_DECISION](RELEASE_DECISION.md).

| ID | Свойство или проверка | Первичное свидетельство | Вывод и ограничение |
| --- | --- | --- | --- |
| E-M1-01 | `T-04 → SR-04 → D-01`; аутентификация и роли | [Тесты](../internal/store/m1_auth_test.go), [результаты](../evidence/m1/tests/tests.json), [описание](SECURITY_EVIDENCE.md#e-m1-01-аутентификация-и-разделение-ролей) | Существующая защита подтверждена на реальном роутере с PostgreSQL; не заменяет DAST и production-проверки |
| AVC-M1-01 | SAST Go-кода | [До исправлений](../evidence/m1/baseline/gosec.json), [повторный отчёт](../evidence/m1/sast/gosec.json), [metadata](../evidence/m1/sast/metadata.json) | PASS: 0 активных находок, 1 учтённое подавление G304. Три G104 исправлены; решения F-M1-01/02 |
| AVC-M1-02 | Секреты в файлах и доступной истории | [Файлы](../evidence/m1/secrets/gitleaks-dir.json), [история](../evidence/m1/secrets/gitleaks-history.json), [metadata](../evidence/m1/secrets/metadata.json) | PASS: 0 находок в файлах и 23 доступных коммитах. Вывод ограничен стандартными правилами Gitleaks и полученными refs |
| CI-M1 | Автоматический запуск трёх заданий | [Workflow](../.github/workflows/m1-security.yml) | Реальный запуск Actions и ссылка на run ещё нужны |
| M2 | Баланс/начисления, SCA, SBOM, образ | Ожидаются материалы M2 | Работа M1 не заменяет эти свидетельства |
| M3 | Order Service, DAST | Ожидаются материалы M3 | Работа M1 не заменяет эти свидетельства |

## Воспроизведение и пробелы

Команды и смысл проверок: [VERIFICATION](VERIFICATION.md), инструкции стенда: [REPRODUCE](REPRODUCE.md). Скрипт [m1-checks.sh](../scripts/m1-checks.sh) сохраняет первичные результаты и отклоняет пропущенные обязательные тесты, активные SAST-находки, ошибки анализа и находки секретов.

Пока отсутствуют удалённый запуск CI, проверка результатов самим M1 и результаты M2/M3, нельзя считать всю работу EK3 и допуск к выпуску завершёнными. После изменения Go-кода, конфигурации или правил нужно повторить затронутые проверки; после изменения маршрутов — расширить матрицу авторизации. Для сдаваемого commit необходимо сохранить артефакты вне временного срока хранения Actions либо постоянно доступную копию.
