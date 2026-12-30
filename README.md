# Frunicate

Self-hosted сервис видеозвонков, конференций и чатов. Один Go-бинарник: HTTP API, WebSocket-сигналинг, встроенный STUN/TURN и собранный фронтенд.

## Возможности

- Личные звонки (WebRTC, P2P) и групповые конференции
- Чат: личные, групповые, каналы, «секретные» чаты с шифрованием на клиенте
- Вложения, голосовые сообщения, стикеры, опросы, чек-листы
- Запись конференций и экспорт записи (ffmpeg, субтитры из чата)
- Демонстрация экрана, трансляция через WHIP (OBS)
- Веб-интерфейс (Svelte 5), Android-клиент, десктоп-агент
- Админ-панель: пользователи, инвайты, квоты хранилища, настройки

## Стек

| Слой | Технологии |
|---|---|
| Backend | Go 1.26, `pion/webrtc`, `pion/turn`, `pgx` (PostgreSQL), `modernc.org/sqlite` |
| Frontend | Svelte 5, TypeScript, Vite |
| Медиа | WebRTC, STUN/TURN, WHIP, ffmpeg |
| Деплой | Docker (multi-stage), nginx |

## Запуск

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

Перед запуском задайте переменные окружения (см. `deploy/docker-compose.yml`):
`PORT`, `DB_PATH`, `DOMAIN`, `ADMIN_USERNAME`, `ADMIN_PASSWORD`, `TURN_SECRET`,
`TURN_PUBLIC_IP`, `TURN_PORT`, `TURN_REALM`, `COOKIE_SECURE`.

Сборка фронтенда и сервера выполняется внутри Dockerfile — на хосте нужен только Docker.

## Структура

```
server/     Go-бэкенд (cmd/server, internal/*)
web/        Svelte-фронтенд
android/    Android-клиент (Kotlin, WebView + WebRTC)
pc-agent/   Десктоп-агент (Rust)
deploy/     Dockerfile, docker-compose, пример конфигурации nginx
```

## Лицензия

Не указана.
