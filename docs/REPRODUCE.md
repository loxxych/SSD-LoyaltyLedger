# Воспроизведение проверок

Из корня Git-репозитория; нужны Go **1.26.0**, Python 3, Git, C-компилятор для `-race`, Docker. Для сопоставления с сохраненным CI используйте проверенный снимок `e6aa7598af15985cf6389414356879bf1684b7d9`. Фактические результаты, включая версию исходного прогона, доступны в [VERIFICATION.md](VERIFICATION.md).

## Автоматические проверки

Отдельная тестовая БД PostgreSQL 17 использует порт **15432**, не занимая 5432:

```bash
docker run --rm -d --name loyaltyledger-m1-postgres \
  -e POSTGRES_USER=loyaltyledger -e POSTGRES_DB=loyaltyledger_test \
  -e POSTGRES_PASSWORD=m1-local-test-db \
  -p 127.0.0.1:15432:5432 postgres:17-alpine
docker exec loyaltyledger-m1-postgres pg_isready -U loyaltyledger -d loyaltyledger_test
```

Дождитесь `accepting connections`, повторив последнюю команду. Пароль относится только к одноразовому стенду. Если 15432 занят, измените порт здесь и в URL:

```bash
export GOTOOLCHAIN=local CGO_ENABLED=1
export TEST_DATABASE_URL='postgres://loyaltyledger:m1-local-test-db@127.0.0.1:15432/loyaltyledger_test?sslmode=disable'
bash scripts/m1-checks.sh tests
go tool cover -func=evidence/m1/tests/coverage.out
```

Скрипт выполняет `go mod download`, `go test -race -count=1 -timeout=15m -json -coverprofile=evidence/m1/tests/coverage.out ./...`, `go vet ./...`, `go build ./...`.

Ожидаются `tests: PASS`, код 0, 176 успешных событий без пропусков; покрытие — 55,9%. Тесты создают отдельные схемы БД. Отсутствие PostgreSQL/обязательного теста не считается успехом. Только цепочка M1:

```bash
REQUIRE_POSTGRES_TESTS=1 go test -race -count=1 -v ./internal/store -run '^TestM1'
docker stop loyaltyledger-m1-postgres
```

Ожидаются 5 тестов и 112 подтестов. Внешний Order Service не требуется.

SAST и поиск секретов:

```bash
go install github.com/securego/gosec/v2/cmd/gosec@v2.22.11
go install github.com/zricethezav/gitleaks/v8@v8.24.3
export PATH="$(go env GOPATH)/bin:$PATH"
git fetch --all --tags
bash scripts/m1-checks.sh sast
bash scripts/m1-checks.sh secrets
```

Для shallow clone предварительно нужен `git fetch --unshallow`. Ожидаются `sast: PASS`, `secrets: PASS`, код 0. `FAIL` означает находку/провал; `BLOCKED` — недостоверно завершённую проверку. Оба блокируют CI.

Gosec проверяет production Go-пакеты; обоснованное исключение G304 для операторского `CONFIG_FILE` видно через `-track-suppressions`. Gitleaks проверяет рабочие файлы и историю всех загруженных refs, скрывая значения через `--redact=100`. В [.gitleaksignore](../.gitleaksignore) записаны точные fingerprints проверенных контрольных сумм файлов из исходного CI, squash merge и ребейза; глобального отключения правила нет. Исторические отчёты также сканируются; неизвестные форматы и недоступные refs не покрыты.

Отчёты находятся в `evidence/m1/{tests,sast,secrets}`: `metadata.json` содержит команды, версии и коды; `tests.json`, `test-summary.json`, `coverage.out`, `gosec.json`, `gitleaks-dir.json`, `gitleaks-history.json` — первичные результаты. GitHub Actions сохраняет artifacts; отсутствие отчёта не означает PASS.

## Ручная цепочка T-04 → SR-04 → D-01

Запустите сервис по [README](../README.md). Используйте существующего незаблокированного тестового пользователя и администратора. Сначала введите данные пользователя, затем администратора; токены сохраняются без вывода:

```bash
BASE='http://localhost:8080'
get_token() {
  python3 -c 'import getpass,json,sys; print("Логин:", file=sys.stderr); name=input(); print(json.dumps({"login":name,"password":getpass.getpass("Пароль: ")}))' |
    curl -fsS "$BASE/api/user/login" -H 'Content-Type: application/json' --data-binary @- |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])'
}
USER_TOKEN=$(get_token)
ADMIN_TOKEN=$(get_token)
BEFORE=$(curl -fsS "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN")
printf '%s\n' "$BEFORE"
USER_ID=$(printf '%s' "$BEFORE" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $ADMIN_TOKEN"
```

Перед продолжением проверьте: оба входа успешны; профиль пользователя — `role: "user"`, `blocked: false`, администратора — `200`, `role: "admin"`.

```bash
curl -i "$BASE/api/admin/users"
curl -i "$BASE/api/admin/users" -H 'Authorization: Bearer invalid'
for path in /api/admin/users /api/admin/orders /api/admin/stats /api/admin/stats/export; do
  curl -i "$BASE$path" -H "Authorization: Bearer $USER_TOKEN"
done
curl -i -X POST "$BASE/api/stats/export" -H "Authorization: Bearer $USER_TOKEN"
curl -i -X PATCH "$BASE/api/admin/users/$USER_ID/block" \
  -H "Authorization: Bearer $USER_TOKEN" -H 'Content-Type: application/json' -d '{"blocked":true}'
AFTER=$(curl -fsS "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN")
test "$BEFORE" = "$AFTER" && printf 'Профиль не изменился\n'
```

Первые два запроса → `401 UNAUTHORIZED`; следующие шесть → `403 FORBIDDEN`, без административных данных. Сравнение подтверждает неизменность профиля. Автотесты дополнительно сравнивают пять таблиц БД.

```bash
curl -i "$BASE/api/admin/users" -H "Authorization: Bearer $ADMIN_TOKEN"
curl -i -X PATCH "$BASE/api/admin/users/$USER_ID/block" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' -d '{"blocked":true}'
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
curl -i -X PATCH "$BASE/api/admin/users/$USER_ID/block" \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' -d '{"blocked":false}'
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
USER_TOKEN=$(get_token)
curl -i "$BASE/api/user/me" -H "Authorization: Bearer $USER_TOKEN"
unset USER_TOKEN ADMIN_TOKEN
```

Ожидаются **200, 204, 401, 204, 401**, затем новый вход тем же пользователем и профиль **200**. Блокировка отзывает сессии; разблокировка старые токены не восстанавливает. Сохраните дату, `git rev-parse HEAD`, метод/URL и статусы, без паролей и токенов.

## Воспроизведение M3

Команды выполняются из корня проекта в Bash. Для интеграционного сценария нужны Go 1.26.12 и тестовый PostgreSQL 17.12. Задайте `TEST_DATABASE_URL` для временной БД с правом `CREATE SCHEMA`, как в разделе тестов, и загрузите зависимости командой `go mod download`.

```bash
REQUIRE_POSTGRES_TESTS=1 go test -race -count=1 -v \
  -run '^TestOrderServiceFailureDoesNotChangeLedger$' ./internal/store
```

Ожидаются восемь успешных негативных подтестов с неизменным балансом 50,00 и положительный контроль с балансом 40,00 и одной записью списания. Для полного прогона используйте `REQUIRE_POSTGRES_TESTS=1 go test -race -count=1 -json ./...`, `go vet ./...` и `go build ./...`. [Протокол цепочки](../evidence/m3/order-tests.jsonl).

### Скан образа и DAST

Используйте [архив образа команды](https://github.com/loxxych/SSD-LoyaltyLedger/blob/b150775e1741157ee0eb9adad001a2d147f1c9bc/artifacts/loyaltyledger-ek3-e6aa759.tar.gz). В клоне с доступом к коммиту M2 архив можно извлечь следующей командой. Пути вывода используют временный каталог для сравнения с сохранёнными первичными результатами.

```bash
output=$(mktemp -d)
git show b150775e1741157ee0eb9adad001a2d147f1c9bc:artifacts/loyaltyledger-ek3-e6aa759.tar.gz \
  > "$output/candidate.tar.gz"
sha256sum "$output/candidate.tar.gz"
docker load -i "$output/candidate.tar.gz"
docker image inspect loyaltyledger:ek3-e6aa759 --format '{{.Id}} {{.Os}}/{{.Architecture}}'
```

Сверьте SHA-256 архива `8190285922582c7bc098c820d320ce76584fcc13f06533ec6e6a2ae49b0c68d2` и ID образа `sha256:6455ce0268818d19593b739981f80a4e7633947325641152759670fdf1cd3719`. [OCI-идентификаторы и сверка сборки](../evidence/m3/image-identity.txt).

```bash
trivy image --input "$output/candidate.tar.gz" --scanners vuln --list-all-pkgs \
  --format json --output "$output/trivy-image.json"
trivy --version > "$output/trivy-version.txt"
```

На Trivy 0.77.0 с базой от 09.12.2026 19:19 UTC было 50 записей. С более новой базой сравнивайте версии пакетов и идентификаторы CVE. [Инструкция Trivy по образам](https://trivy.dev/docs/latest/target/container_image/).

Для DAST нужны Linux или WSL2 с Docker Engine в том же Linux-окружении, `nsenter`, `ip`, curl, Python 3 и возможность войти в сетевой namespace процесса Docker. Запускайте следующую команду с соответствующими правами. На `x86_64` для архива `arm64` задайте `M3_QEMU_AARCH64` с абсолютным путём к статическому `qemu-aarch64`; исходный прогон был на QEMU 8.1.5. На `arm64` и при готовой эмуляции Docker эта переменная не нужна.

```bash
M3_OUTPUT_DIR="$output" bash scripts/m3-dast.sh
```

Ожидаются успешные проверки 16 пар метод/маршрут, ответы с действующими токенами двух ролей и очередь ZAP 0. Количество повторных запросов баланса зависит от времени обработки заказа. Результаты записываются в `zap-run.json`, `zap-alerts.json` и `dast-stand.txt`. Стенд использует временную БД и удаляет свои контейнеры после прогона. [Пассивный анализ ZAP](https://www.zaproxy.org/docs/desktop/addons/passive-scanner/).
