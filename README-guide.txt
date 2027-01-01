Fintech Radar — Telegram guide and operations menu

Основано на bot.go и menu.go из ранее переданного fintech-income-sources-ui.zip.
Обновляет только эти два файла, добавляет guide.go, guide_test.go и 8 картинок.

Перед распаковкой сохраните текущие bot.go и menu.go или сделайте git commit.
Распакуйте архив из корня fintech-radar, затем:
gofmt -w internal/telegram/bot.go internal/telegram/menu.go internal/telegram/guide.go internal/telegram/guide_test.go
go test ./internal/telegram -run 'TestGuide' -v -count=1
go test ./... -count=1

Проверьте в Telegram:
1. /start и новое главное меню.
2. Операции: пополнение, расход, история (старые обработчики).
3. Гайд: обложка, все 7 разделов, назад/далее, все разделы, главное меню.
4. Устаревшие кнопки ранее закрытого гайда не должны менять страницу.
5. Повторно откройте источники дохода и обязательства.

Фото и кнопки нативные Telegram. Подпись отображается средствами Telegram,
поэтому внешний вид и размеры немного отличаются от HTML-макета.
После финансовых операций сохраняется прежнее поведение: возврат в главное меню.
