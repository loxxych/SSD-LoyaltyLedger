# Воспроизведение проверок M1

Команды выполняются из корня репозитория. Состояние проверок и границы результата: [VERIFICATION.md](VERIFICATION.md). Для проверки подготавливаются отдельные тестовые данные; рабочую базу магазина использовать не нужно.

## Полный автоматический запуск

GitHub Actions запускает `.github/workflows/m1-security.yml` на push и pull request. Три независимые задачи: тесты/сборка, gosec, Gitleaks. Результаты доступны в Artifacts даже при ошибке проверки, если скрипт успел сформировать отчёт. Отсутствие отчёта не считается успешной проверкой.

Для локального повтора нужны Go **1.26.0**, Python 3, Git, C-компилятор для `-race` и PostgreSQL 17. У пользователя БД должно быть право `CREATE SCHEMA`. База доступна на адресе из `TEST_DATABASE_URL`; пароль не записывается скриптом в метаданные. Каждый интеграционный тест создаёт отдельную схему и удаляет её после завершения.

Пример отдельной тестовой БД через Docker, без использования занятого порта 5432:

```bash
docker run --rm -d --name loyaltyledger-m1-postgres \
  -e POSTGRES_USER=loyaltyledger \
  -e POSTGRES_DB=loyaltyledger_test \
  -e POSTGRES_PASSWORD=m1-local-test-db \
  -p 127.0.0.1:15432:5432 postgres:17-alpine
docker exec loyaltyledger-m1-postgres pg_isready -U loyaltyledger -d loyaltyledger_test
```

Дождитесь `accepting connections`; при необходимости повторите последнюю команду. Пароль выше относится только к одноразовой локальной тестовой БД. Если 15432 занят, выберите другой порт и измените URL ниже.

```bash
export TEST_DATABASE_URL='postgres://loyaltyledger:m1-local-test-db@127.0.0.1:15432/loyaltyledger_test?sslmode=disable'
bash scripts/m1-checks.sh tests
```

Ожидается `tests: PASS`, код завершения 0. Выполняются `go mod download`, `go test -race -count=1 -timeout=15m -json -coverprofile=... ./...`, `go vet ./...`, `go build ./...`. Любая ошибка, пропуск теста или отсутствие обязательного теста делает проверку неуспешной. Без `TEST_DATABASE_URL` полного успешного результата не будет.

Сводка — `evidence/m1/tests/test-summary.json`, события тестов — `tests.json`, покрытие — `coverage.out`, команды и коды завершения — `metadata.json`. Посмотреть покрытие:

```bash
go tool cover -func=evidence/m1/tests/coverage.out
```

Только цепочка M1, без остальных тестов:

```bash
REQUIRE_POSTGRES_TESTS=1 go test -race -count=1 -v ./internal/store -run '^TestM1'
```

Ожидается 5 верхнеуровневых тестов и 112 подтестов без `FAIL`/`SKIP`. Это интеграционные проверки настоящего роутера, middleware, бизнес-логики и PostgreSQL; внешний Order Service не нужен. Тестовый HTTP-сервер фиксирует ошибку, если отклонённый запрос всё же дошёл до внешней интеграции.

После работы остановите только созданную тестовую БД:

```bash
docker stop loyaltyledger-m1-postgres
```

Альтернатива для обычного прогона тестов проекта без установленного Go — `docker compose --profile test run --rm tests` после настройки `.env`. Эта команда выполняет Go-тесты, vet и build, но не три задачи M1 со сканерами и сохранением их отчётов. Основной воспроизводимый запуск M1 — GitHub Actions или скрипты выше.

## SAST и поиск секретов

Установка закреплённых версий; каталог Go bin должен быть в PATH:

```bash
go install github.com/securego/gosec/v2/cmd/gosec@v2.22.11
go install github.com/zricethezav/gitleaks/v8@v8.24.3
export PATH="$(go env GOPATH)/bin:$PATH"
bash scripts/m1-checks.sh sast
bash scripts/m1-checks.sh secrets
```

Ожидаются `sast: PASS` и `secrets: PASS`, код 0. `FAIL` означает находку или провал проверки; `BLOCKED` — проверка не завершена достоверно, например нет Git-истории или сломан инструмент. Оба состояния дают ненулевой код и блокируют CI.

SAST использует все штатные правила gosec для production Go-пакетов. Тестовые файлы не входят в эту область. Единственное разрешённое точечное исключение — G304 для `CONFIG_FILE`: путь задаёт оператор процесса, не HTTP-пользователь. Обоснование находится в коде и [F-M1-02](FINDINGS_REGISTER.md). Подавление остаётся видимым благодаря `-track-suppressions`; глобального отключения G304 нет.

Gitleaks использует штатные правила закреплённой версии. Проверяются текущие отслеживаемые и неигнорируемые файлы, затем все доступные Git-ветки/теги через `--log-opts=--all`. Секреты в отчётах скрываются через `--redact=100`. Сгенерированные `evidence/`, `.tools/`, `__pycache__` исключены из сканирования текущих файлов; документация и `.env.example` включены. Уже отслеживаемый `.env` также включается. Локальные игнорируемые секреты не входят в эту область. Исключения текущего дерева не исключают файлы из Git-истории.

ZIP не содержит Git-историю. Для второго сканирования нужен настоящий clone. В shallow clone сначала выполните `git fetch --unshallow`; затем `git fetch --all --tags`. Число доступных коммитов может отличаться от локального отчёта после появления новых веток. Нулевая находка не доказывает отсутствие любых паролей: простой пароль-заглушка может не соответствовать правилам детектора.

## Ручная проверка T-04 → SR-04 → D-01

Это инструкция для самостоятельного запуска. Локальные автоматические результаты не выдаются за ручной прогон участником. Требуются работающий сервис на 8080, Python 3 и два токена. При необходимости запуск приложения и заглушки описан в [README](../README.md). В уже существующем `.env` не перезаписывайте значения примером.

Создайте отдельного пользователя с уникальным логином; `token` из ответа сохраняется в переменной, не в отчёте:

```bash
BASE='http://localhost:8080'
LOGIN="m1-check-$(date +%s)"
USER_TOKEN=$(curl -fsS "$BASE/api/user/register" \
  -H 'Content-Type: application/json' \
  -d "{\"login\":\"$LOGIN\",\"password\":\"m1-local-test-password\"}" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
USER_ID=$(curl -fsS "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN" \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
```

Ожидается `200`, `role: "user"`, `blocked: false`. Если регистрация не прошла, не продолжайте с пустым токеном: иначе вы проверите только отсутствие аутентификации.

Войдите администратором. В команде ниже указаны значения из `.env.example`; если ваши отличаются, подставьте свои. Не сохраняйте ответ с токеном в публичный отчёт.

```bash
ADMIN_TOKEN=$(curl -fsS "$BASE/api/user/login" \
  -H 'Content-Type: application/json' \
  -d '{"login":"admin","password":"change-this-admin-password"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $ADMIN_TOKEN"
```

Ожидается `200`, `role: "admin"`.

Проверка всех административных маршрутов токеном обычного пользователя:

```bash
for path in /api/admin/users /api/admin/orders /api/admin/stats /api/admin/stats/export; do
  curl -i "$BASE$path" -H "Authorization: Bearer $USER_TOKEN"
done
curl -i -X POST "$BASE/api/stats/export" -H "Authorization: Bearer $USER_TOKEN"
curl -i -X PATCH "$BASE/api/admin/users/$USER_ID/block" \
  -H "Authorization: Bearer $USER_TOKEN" -H 'Content-Type: application/json' \
  -d '{"blocked":true}'
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
```

Первые шесть запросов: **403**, JSON `code: "FORBIDDEN"`, административные данные не возвращаются. Последний: **200**, `blocked: false`; запрещённая попытка блокировки состояние пользователя не изменила. В автоматических тестах дополнительно сравнивается полный снимок пяти таблиц БД до и после каждого отказа.

Контроль аутентификации и разрешённого доступа:

```bash
curl -i "$BASE/api/admin/users"
curl -i "$BASE/api/admin/users" -H 'Authorization: Bearer invalid'
curl -i "$BASE/api/admin/users" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -i -X PATCH "$BASE/api/admin/users/$USER_ID/block" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"blocked":true}'
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
curl -i -X PATCH "$BASE/api/admin/users/$USER_ID/block" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"blocked":false}'
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
```

Ожидаемые статусы по порядку: **401, 401, 200, 204, 401, 204, 401**. После разблокировки старый токен не восстанавливается; нужен новый вход. Это подтверждает разрешённую административную операцию и отзыв сессии, а не только постоянный отказ сервера всем клиентам.

Для ручного отчёта запишите commit (`git rev-parse HEAD`), дату, версию среды, метод/URL, ожидаемый и фактический статус, проверенное изменение состояния. Токены и пароли замените на `[REDACTED]`. Отдельно укажите, что цепочка проверена вами, только после выполнения команд.

## Границы воспроизведения

Сохранённые локальные прогоны выполнены на Linux, Go 1.26.0 и PostgreSQL 17.12. Docker-команды приведены для пользовательского стенда; в среде подготовки Docker и GitHub runner не запускались. TLS, публикация приложения, SCA/SBOM, образ приложения, DAST и доверие к Order Service относятся к отдельным проверкам команды. Не переносите вывод M1 на эти области.
