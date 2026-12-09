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

Gosec проверяет production Go-пакеты; обоснованное исключение G304 для операторского `CONFIG_FILE` видно через `-track-suppressions`. Gitleaks проверяет рабочие файлы и историю всех загруженных refs, скрывая значения через `--redact=100`. В [.gitleaksignore](../.gitleaksignore) находятся **15 точных fingerprints** проверенных контрольных сумм файлов из CI-1; глобального отключения правила нет. Исторические отчёты также сканируются; неизвестные форматы и недоступные refs не покрыты.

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

## Анализ Go-зависимостей (SCA)

Для повтора на проверенном снимке из корня репозитория подготовьте чистую копию исходников. Скрипту нужны Go, Bash, доступ к Go-модулям и к `vuln.go.dev`.

```bash
revision=e6aa7598af15985cf6389414356879bf1684b7d9
sca_script="$PWD/scripts/sca.sh"
source_dir=$(mktemp -d)
report_dir=$(mktemp -d)
git archive "$revision" | tar -xf - -C "$source_dir"
(cd "$source_dir" && SCA_REVISION="$revision" bash "$sca_script" "$report_dir")
```

Сценарий использует Go 1.26.12 и govulncheck v1.10.0. В каталоге отчетов появятся `run.txt`, `modules.txt`, `packages.txt`, `source.txt` и `source.json`. Машинный отчет сохраняется потоком JSON. В текстовом режиме код 0 означает отсутствие достижимых находок. По повторному прогону сохранены 20 сигналов на уровне модуля и 0 достижимых вызовов. [Результаты и интерпретация](VERIFICATION.md#avc-m2-sca-анализ-go-зависимостей).

SCA относится к исходникам Go. Проверка готового контейнерного образа относится к направлению M3.
