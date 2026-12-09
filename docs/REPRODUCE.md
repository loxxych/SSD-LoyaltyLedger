# Воспроизведение сборки и проверок

Заполните по фактическим запускам кандидата. Укажите условия, команды и ожидаемые признаки; не объявляйте запуск успешным до его выполнения.

## Кандидат и среда

- Версия кода кандидата: `71f15583f5ee1c5b25bbc24650782c1ee43abdd7`. Тесты E-06 запущены на отдельной копии файлов из этого коммита.
- Образ кандидата: `loyaltyledger:ek3-71f1558` (Linux arm64), ID `sha256:a413fec02e19c32fc4f54743b84af15ff73266be45cdd9b8d09ea38874cb0473`. Запуск проверен с Docker 29.1.2, Compose v2.40.3 и PostgreSQL 17.11.
- Среда тестов E-06: Go 1.26.12 (Linux arm64) в контейнере `tests`, PostgreSQL 17.11 в отдельном контейнере. Compose задает `TEST_DATABASE_URL`, а тесты создают временную схему и применяют миграции.
- Тестовые данные: синтетические пользователи, заказы и суммы создаются самими тестами. HTTP сценарий использует тестовую заглушку Order Service.
- [Вывод тестов Go в Compose](../evidence/compose-tests-71f1558.txt).

## Локальный стенд

Из корня репозитория:

```bash
cp .env.example .env
# Заполнить локальными значениями; .env не добавлять в Git

docker compose --profile local up --build -d
curl -i http://localhost:8080/readyz
docker compose ps
```

Проверенные ожидаемые результаты и тестовые сценарии: **заполнить**. Базовая инструкция запуска есть в [`README.md`](../README.md).

## Сборка и проверка образа кандидата

Из корня репозитория экспортируйте файлы выбранного коммита в отдельный каталог. Docker использует Dockerfile и файлы именно этой версии.

```bash
revision=71f15583f5ee1c5b25bbc24650782c1ee43abdd7
source_dir=$(mktemp -d)
git archive "$revision" | tar -xf - -C "$source_dir"
docker build --label "org.opencontainers.image.revision=$revision" \
  -t loyaltyledger:ek3-71f1558 "$source_dir"
docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' loyaltyledger:ek3-71f1558
```

Для прогона на ранее проверенной сборке загрузите сохраненный архив командой `docker load -i artifacts/loyaltyledger-ek3-71f1558.tar.gz` и сверьте ID образа с указанным выше. Контрольная сумма архива SHA-256: `e192cc25a2c81c28c72aad53e37da717c703714784c4e1c8347a3b0094e20cc4`. Архив сохраняется локально в `artifacts/` и передается команде отдельно от Git. Новая сборка из того же коммита может иметь другой ID.

Для стенда используйте отдельный Compose-проект с новой тестовой базой. Конфигурация берет один готовый образ для API и заглушки. Для запуска ниже нужны Python 3 и учебные параметры из `.env.example`.

```bash
export EK3_IMAGE=loyaltyledger:ek3-71f1558
project_name="loyaltyledger-ek3-$(date +%s)"
ek3_compose() {
  docker compose --env-file "$PWD/.env.example" -p "$project_name" \
    -f "$source_dir/compose.yaml" -f "$PWD/compose.ek3.yaml" "$@"
}
ek3_compose --profile local up -d --no-build --wait postgres app orderstub
python3 scripts/ek3_bonus_check.py "http://$(ek3_compose port app 8080)"
ek3_compose --profile test run --rm tests
ek3_compose --profile local --profile test down --volumes
```

Проверка API завершается строкой `PASS`. После начисления ожидается 50.00 баллов, а после списания и повтора остаются 30.00 баллов и одна запись истории. Контейнер `tests` отдельно запускает проверки исходников с PostgreSQL. Последняя команда удаляет контейнеры и временные тома выбранного тестового проекта. [Вывод сборки](../evidence/image-build-71f1558.txt), [вывод проверки API](../evidence/bonus-image-71f1558.txt).

## Тесты и сканеры

Интеграционные тесты требуют PostgreSQL и `TEST_DATABASE_URL`; проверьте, что они выполнялись, а не были пропущены.

```bash
go test -race ./...
go vet ./...
go build ./...
```

Команда `ek3_compose --profile test run --rm tests` завершилась с кодом 0. Она выполнила `go test -race -count=1 -v ./...`, `go vet ./...` и `go build ./...`. Интеграционные тесты PostgreSQL прошли без пропусков. [Вывод Compose](../evidence/compose-tests-71f1558.txt). Команды, области и версии сканеров, отчеты и ограничения: [`VERIFICATION.md`](VERIFICATION.md). DAST запускать только на изолированном тестовом стенде.

## Ограничения

- Непокрытые сценарии/классы проверок: **не заполнено**.
- Внешние условия, без которых воспроизведение не работает: **не заполнено**.
