# Воспроизведение проверок

## Кандидат и среда

- Для итоговых проверок используйте корень сдаваемого комплекта, зафиксированного SHA или тегом `ek3`. Здесь находятся скрипты, дополнительный тест Order Service, Compose-конфигурация и архив образа.
- Для сравнения с CI используйте интегрированный снимок `0823ca473c67a9a8779e44d519a637ab6cd70f51`. Тесты, vet, сборка, SAST и поиск секретов выполнены на Linux с Go 1.26.0, тесты использовали PostgreSQL 17.12. Для локального запуска нужны Python 3, Git, C-компилятор для `-race` и Docker.
- Для повторной сборки образа используйте исходники `e6aa7598af15985cf6389414356879bf1684b7d9`. Для повторения сохраненных HTTP-проверок с тем же образом используйте [архив](#сборка-и-проверка-образа-кандидата). Среды SCA, SBOM и M3 приведены в соответствующих разделах.
- Сверяйте фактические результаты с [VERIFICATION.md](VERIFICATION.md).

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

Ожидаются `tests: PASS`, код 0 и 186 успешных тестовых событий в интегрированном наборе: 28 тестов и 158 подтестов без пропусков. Исторический прогон на `e6aa759` дал 176 успешных событий и покрытие 55,9%. Тесты создают отдельные схемы БД. Скрипт требует PostgreSQL и запуск обязательных тестов. Для отдельного запуска цепочки M1 выполните:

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

Gosec проверяет production Go-пакеты; обоснованное исключение G304 для операторского `CONFIG_FILE` видно через `-track-suppressions`. Gitleaks проверяет рабочие файлы и историю всех загруженных refs, скрывая значения через `--redact=100`. В [.gitleaksignore](../.gitleaksignore) записаны точные fingerprints проверенных контрольных сумм файлов из исходного CI, squash merge и ребейза; глобального отключения правила нет. Для двух машинных отчетов SCA правило поиска токенов исключает только проверенный формат публичных ссылок на коммиты. [Настройка](../.gitleaks.toml) · [F-M2-02](FINDINGS_REGISTER.md#f-m2-02-ссылки-на-исправления-распознаны-как-токены). Исторические отчёты также сканируются; неизвестные форматы и недоступные refs не покрыты.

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

## Сборка и проверка образа кандидата

Из корня сдаваемого комплекта экспортируйте исходники образа в отдельный каталог. Этот каталог нужен для Compose и для повторной сборки.

```bash
revision=e6aa7598af15985cf6389414356879bf1684b7d9
source_dir=$(mktemp -d)
git archive "$revision" | tar -xf - -C "$source_dir"
```

Для проверки процесса сборки используйте отдельный тег:

```bash
docker build --platform linux/arm64 --label "org.opencontainers.image.revision=$revision" \
  -t loyaltyledger:ek3-e6aa759-rebuilt "$source_dir"
docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' loyaltyledger:ek3-e6aa759-rebuilt
```

Для прогона на ранее проверенной сборке загрузите сохраненный архив командой `docker load -i artifacts/loyaltyledger-ek3-e6aa759.tar.gz`. Контрольная сумма архива SHA-256: `8190285922582c7bc098c820d320ce76584fcc13f06533ec6e6a2ae49b0c68d2`. Сверьте ID образа `sha256:6455ce0268818d19593b739981f80a4e7633947325641152759670fdf1cd3719` командой `docker image inspect loyaltyledger:ek3-e6aa759 --format '{{.Id}}'`. Digest OCI-индекса `sha256:cc19d642aac567e07e32f670e24f3015fdacf52b4b548b9ad7cdf20acb31b238` указан в архиве. Новая сборка из того же коммита может иметь другой ID. Сохраненные отчеты по предыдущему снимку `71f1558` описаны в [истории SCA и SBOM](VERIFICATION.md#avc-m2-sca-анализ-go-зависимостей).

Для стенда используйте отдельный Compose-проект с новой тестовой базой. Конфигурация берет один готовый образ для API и заглушки. Для запуска ниже нужны Python 3 и учебные параметры из `.env.example`.

```bash
export EK3_IMAGE=loyaltyledger:ek3-e6aa759
project_name="loyaltyledger-ek3-$(date +%s)"
ek3_compose() {
  docker compose --env-file "$PWD/.env.example" -p "$project_name" \
    -f "$source_dir/compose.yaml" -f "$PWD/compose.ek3.yaml" "$@"
}
ek3_compose --profile local up -d --no-build --wait postgres app orderstub
python3 scripts/ek3_bonus_check.py "http://$(ek3_compose port app 8080)"
ek3_compose --profile test run --rm -e REQUIRE_POSTGRES_TESTS=1 tests
ek3_compose --profile local --profile test down --volumes
```

Проверка API завершается строкой `PASS`. После начисления ожидается 50.00 баллов, а после списания и повтора остаются 30.00 баллов и одна запись истории. Контейнер `tests` запускает проверки экспортированных исходников `e6aa759` с PostgreSQL 17.11. Для полного набора с тестом Order Service используйте [интегрированный комплект](#автоматические-проверки). Последняя команда удаляет контейнеры и временные тома выбранного тестового проекта. [Вывод сборки](../evidence/image-build-e6aa759.txt), [вывод тестов в Compose](../evidence/compose-tests-e6aa759.txt), [вывод проверки API](../evidence/bonus-image-e6aa759.txt).

## Ручная цепочка бонусных операций

Используйте свежий стенд из раздела выше. Для ручного показа выполните шаги до `up --wait` включительно, затем пройдите сценарий ниже. Нужна чистая база, чтобы первый обычный пользователь получил тестовые заказы из заглушки. После ручного показа остановите стенд командой `ek3_compose --profile local --profile test down --volumes`. Для запуска Python-проверки создайте новый чистый стенд.

```bash
BASE="http://$(ek3_compose port app 8080)"
TOKEN=$(curl -fsS "$BASE/api/user/register" \
  -H 'Content-Type: application/json' \
  -d '{"login":"ek3-demo","password":"ek3-demo-password"}' |
  python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
curl -i "$BASE/api/user/orders" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: text/plain' --data '79927398713'
curl -i "$BASE/api/user/balance" -H "Authorization: Bearer $TOKEN"
```

Первый запрос на загрузку дает 202. После фоновой обработки запрос баланса показывает 50.00. Повторите запрос на загрузку того же номера. Ожидается 200, баланс остается 50.00.

```bash
withdraw() {
  curl -i "$BASE/api/user/balance/withdraw" -H "Authorization: Bearer $TOKEN" \
    -H 'Content-Type: application/json' \
    --data "{\"order\":\"12345678903\",\"sum\":$1}"
}
withdraw 20
withdraw 20
withdraw 21
curl -i "$BASE/api/user/balance" -H "Authorization: Bearer $TOKEN"
curl -i "$BASE/api/user/withdrawals" -H "Authorization: Bearer $TOKEN"
unset TOKEN
```

Ожидаются 200, 200 и 409. В балансе 30.00, в истории одна запись на 20.00. Фактический HTTP прогон этого сценария зафиксирован [автоматической проверкой](../evidence/bonus-image-e6aa759.txt).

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

## Ведомость компонентов (SBOM)

Из корня репозитория запустите Syft через сценарий. Нужны Docker и Python 3. Сценарий сверит версию кода с меткой образа и сформирует раздельные CycloneDX JSON для исходников и образа. Для инвентаризации контейнер приложения запускать не требуется.

```bash
output_dir=$(mktemp -d)
image_archive=artifacts/loyaltyledger-ek3-e6aa759.tar.gz
bash scripts/sbom.sh e6aa759 "$image_archive" "$output_dir"
```

Ожидаемые файлы: `source.cdx.json`, `image.cdx.json` и `run-info.json`. SHA исходников и digest OCI-индекса записываются в ведомости и метаданные. В первичных метаданных digest указан в поле `image_id`. [Связь с Docker image ID](../evidence/m3/image-identity.txt). Чтобы отдельно получить разрешенный граф Go, выполните `GOTOOLCHAIN=go1.26.12 go list -m all` в снимке исходников `e6aa759`. [Результаты и интерпретация](VERIFICATION.md#avc-m2-sbom-ведомость-компонентов).

## Параллельный повтор списания через API

Поднимите новый стенд из раздела [сборки и проверки образа](#сборка-и-проверка-образа-кандидата) до команды `up --wait` включительно. Используйте архив образа `e6aa759` и чистую базу. Для этого сценария нужно запустить отдельный экземпляр тестового стенда. Последовательную проверку бонусов на той же базе предварительно не запускайте.

```bash
python3 scripts/ek3_bonus_concurrent.py "http://$(ek3_compose port app 8080)"
ek3_compose --profile local --profile test down --volumes
```

Сценарий регистрирует учебного пользователя, открывает вторую сессию и проверяет начальный баланс и пустую историю. Для успеха нужны пересечение клиентских интервалов, оба статуса 200, остаток 30.00 и ровно одна запись на 20.00. [Вывод прогона](../evidence/bonus-api-concurrent-e6aa759.txt).

## Воспроизведение M3

Команды выполняются из корня сдаваемого комплекта в Bash. Этот комплект содержит `internal/store/m3_order_service_test.go` и скрипт DAST. Для воспроизведения локального прогона M3 используйте Go 1.26.12 и тестовый PostgreSQL 17.12. Задайте `TEST_DATABASE_URL` для временной БД с правом `CREATE SCHEMA`, как в разделе тестов, и загрузите зависимости командой `go mod download`.

```bash
REQUIRE_POSTGRES_TESTS=1 go test -race -count=1 -v \
  -run '^TestOrderServiceFailureDoesNotChangeLedger$' ./internal/store
```

Ожидаются восемь успешных негативных подтестов с неизменным балансом 50,00 и положительный контроль с балансом 40,00 и одной записью списания. Для полного прогона используйте `REQUIRE_POSTGRES_TESTS=1 go test -race -count=1 -json ./...`, `go vet ./...` и `go build ./...`. [Протокол цепочки](../evidence/m3/order-tests.jsonl).

### Скан образа и DAST

Используйте [архив образа команды](../artifacts/loyaltyledger-ek3-e6aa759.tar.gz). Пути вывода используют временный каталог для сравнения с сохранёнными первичными результатами.

```bash
output=$(mktemp -d)
candidate=artifacts/loyaltyledger-ek3-e6aa759.tar.gz
sha256sum "$candidate"
docker load -i "$candidate"
docker image inspect loyaltyledger:ek3-e6aa759 --format '{{.Id}} {{.Os}}/{{.Architecture}}'
```

Сверьте SHA-256 архива `8190285922582c7bc098c820d320ce76584fcc13f06533ec6e6a2ae49b0c68d2` и ID образа `sha256:6455ce0268818d19593b739981f80a4e7633947325641152759670fdf1cd3719`. [OCI-идентификаторы и сверка сборки](../evidence/m3/image-identity.txt).

```bash
trivy image --input "$candidate" --scanners vuln --list-all-pkgs \
  --format json --output "$output/trivy-image.json"
trivy --version > "$output/trivy-version.txt"
```

На Trivy 0.77.0 с базой от 09.12.2026 19:19 UTC было 50 записей. С более новой базой сравнивайте версии пакетов и идентификаторы CVE. [Инструкция Trivy по образам](https://trivy.dev/docs/latest/target/container_image/).

Для DAST нужны Linux или WSL2 с Docker Engine в том же Linux-окружении, `nsenter`, `ip`, curl, Python 3 и возможность войти в сетевой namespace процесса Docker. Запускайте следующую команду с соответствующими правами. На `x86_64` для архива `arm64` задайте `M3_QEMU_AARCH64` с абсолютным путём к статическому `qemu-aarch64`; исходный прогон был на QEMU 8.1.5. На `arm64` и при готовой эмуляции Docker эта переменная не нужна.

```bash
M3_OUTPUT_DIR="$output" bash scripts/m3-dast.sh
```

Ожидаются успешные проверки 16 пар метод/маршрут, ответы с действующими токенами двух ролей и очередь ZAP 0. Количество повторных запросов баланса зависит от времени обработки заказа. Результаты записываются в `zap-run.json`, `zap-alerts.json` и `dast-stand.txt`. Стенд использует временную БД и удаляет свои контейнеры после прогона. [Пассивный анализ ZAP](https://www.zaproxy.org/docs/desktop/addons/passive-scanner/).
