# Release verification

Самостоятельный владелец внутри семейства Software acceptance. Новый Go Module
содержит offline verification pipeline, private authorization и отдельную
history/operation lifecycle; настоящие consumers находятся в
`cmd/ardents-next/release.go` и новом Installation. Приёмка всей реализации ведётся в
[задаче Release](https://github.com/dianabuilds/ardents-network/issues/505).

**Вопрос домена:** разрешены ли именно эти программные байты для этого назначения?

**Входит:** аутентификация Release, привязка к точному артефакту и платформе,
ограничения актуальности и монотонная история, непрозрачное разрешение.

**Не входит:** первичное Enrollment-доверие, загрузка, активация и замена файлов,
запуск worker, подпись чужих полномочий или автоматический откат.

**Состояние и завершение:** собственные долговечные floors и точное разрешение;
сомнительная запись или устаревшее состояние не создают успешную авторизацию.
Замена программных файлов не откатывает историю доверия.

**Соседи:** Enrollment сохраняет первичное происхождение; Installation проверяет
разрешение на точные устанавливаемые байты; Execution отдельно проверяет
реальный запуск. Custody хранит полномочия подписи по назначению.

**Где искать обязанности:** `internal/domain/release` и Release-проверки установочных
и runtime-композиций. Не переносить их общий жизненный цикл в этот домен.

**Основа:** [контракт](../../../docs/technical/release-update-custody.md),
[карта доменов](../../../docs/development/domain-map.md).

## Проект до реализации

Этот проект предшествовал реализации и сам не доказывает её приёмку. Он сохраняет
текущий профиль Release и ADR-0119. Его задача — определить authority,
consistency и termination до переноса механизмов. Старый runtime не становится
зависимостью нового владельца. Конкретная реализация допускается только через
выбранную задачу C0 с настоящим новым consumer и зарегистрированными imports.

### Один владелец доверия, отдельные операции

Verifier владеет одним installation-local корнем доверия, exclusive lease,
принятыми Root и floors четырёх верхних ролей. Последовательная evaluation
решает, разрешён ли точный target с точными байтами и local binding.
Публичная проекция результата не является authority: opaque authorization
хранит private snapshot, нулевое значение недействительно, наружу возвращаются
копии. Изменение публичного Decision не меняет доказательство.

Enrollment подтверждает независимое происхождение первого комплекта, но не
решает Release policy. Composition переводит его подтверждённые имена и байты
в закрытый offline metadata input. Release не принимает manifest pin как
право обновления. При последующих проверках исходный доверенный Root и floors
определяются собственной сохранённой историей; новый bundle не сбрасывает их.
`OpenRetained` открывает только полную сохранённую историю: отсутствие корня,
marker или floors любой верхней роли не создаёт initial trust. Он использует
ту же exclusive lease, recovery и durability confirmation, что обычный `Open`.
`FloorSet.Complete` принадлежит Release и проверяет наличие versions/digests
всех четырёх ролей; retained opening и Installation используют одно правило.
Полная detached проекция не аутентифицирует metadata и не выдаёт authorization.
Все операции с floors проверяют исходный каталог и удерживаемую lease; потеря
любой из этих связей навсегда прекращает работу данного Verifier. На Unix
чтение, публикация, восстановление и flush разрешают имена через удерживаемый
`os.Root`. Windows сохраняет native parent/root pins, original lease, точные
creation descriptors и write-through rename. Подтверждённые floors перечитываются
после commit; перед финальной передачей authorization повторяется проверка
исходной custody вне state mutex. Отмена и Close сохраняют свой handoff barrier.
Linux-only `CheckHistoryPath` сопоставляет canonical declaration вызывающего с
исходным Verifier, проверяет удерживаемые с открытия native directory и lock-file
identities до и после чтения floors под его operation gate. Подмена до первого
наблюдения Installation также отказывает; возврат pathname не снимает отказ.
Он не выдаёт
root, lease или authorization. Source Installation отдельно удерживает свои
read-only native directory pins и private initial commitment; равные metadata
в другом полном history не заменяют исходный путь. Целевые private proofs всё
равно проверяются через `CheckAuthorizations`.
Новый Installation аутентифицирует пару через реальные последовательные
`Evaluate`; отказ второй оценки не возвращает floors первой.
Installation сохраняет свою транзакцию и проверяет соответствие конкретных
устанавливаемых ресурсов; Execution проверяет реальный квалифицированный запуск.
Ни один из этих владельцев не получает Release storage или signing key.

### Видимые этапы

1. **Admission операции.** Проверить исходный context, закрытый local binding,
   фиксированное UTC reference time и bounded input. Сохранить один private
   snapshot всех metadata и artifact bytes до проверки подписей. Caller не
   меняет переданный input во время его копирования; после admission owner
   не перечитывает внешние mutable maps или файлы. Awaiting операции
   сериализуются на одном Verifier; отмена ожидания не начинает verification.
2. **Исходная история.** Под lease прочитать целую подтверждённую историю.
   Отличать действительно новый корень от повреждённого retained root.
   Потерянный pointer при retained generation не означает initial enrollment.
   Foreign, malformed, partial и uncertain state не разрешают новый target.
   Первая инициализация, оборванная между созданием lease, маркера или каталога
   `generations` и завершением записи, оставляет partial state: каждое открытие
   отказывает, ничего не дополняется на месте, этажи корня с записями
   сохраняются. Такая инициализация начинается на новом пустом каталоге.
3. **Root.** Проверить текущий Root и последовательную цепь вращения.
   Набор роли содержит пять различных canonical key identities с различным
   нормализованным public key material; дополнительные поля и другое кодирование
   того же ключа не увеличивают их число. Duplicate JSON fields не принимаются.
   Каждый проверенный successor Root публикуется durably до использования
   для следующего Root или metadata. Последующий отказ не откатывает
   уже подтверждённый Root. Не добавлять delegated targets, ambient cache,
   downloader или несколько repositories.
4. **Metadata.** Аутентифицировать timestamp, snapshot и единственный top-level
   targets; проверить expiry на одном reference time, versions/digests и
   consistent-snapshot references. Неиспользованные metadata, превышение
   resource bounds, равная версия с другим digest и rollback отказывают.
5. **Target и policy.** Проверить canonical target path, actual artifact
   length/digest, platform/architecture/environment/Network, существующую
   custom identity и builder commitments. Build safety и protocol transition
   остаются разными правилами; ordinary/emergency thresholds и временные
   границы сохраняются. Ошибка классифицируется по причине, не по substring
   текста другой ошибки.
6. **Commit.** Проверить исходный context перед durable effect. Опубликовать
   целые metadata floors после всех принимающих проверок. При uncertainty
   не выдавать authorization и не пытаться вернуть более старые floors.
   Прочитать подтверждённый результат либо удержать fail-closed outcome.
7. **Handoff.** Повторно проверить исходную отмену и живой Verifier перед
   выдачей private authorization. Отмена после durable commit не отменяет
   floors, но не превращается в успешную передачу права. Close сначала
   прекращает admission, отменяет/соединяет admitted работу, затем освобождает
   lease; поздняя evaluation не работает с освобождённым корнем.

Исход различает причину. `release-invalid` означает неверный вход выпуска —
metadata, target или policy; `release-conflict` и `release-incompatible` остаются
его собственными классами. `release-unavailable` означает, что владелец или
долговечная история недоступны, включая отказ чтения и публикации floors; причина
сохраняется в `Err()`. Нулевые `Floors` у такого исхода означают отсутствие
наблюдения, а не пустую историю, и ни при каком исходе не дают authorization.

Root-only publication и полная группа metadata floors — разные допустимые
durable состояния. Это не единая атомарная транзакция на всю evaluation.
Точные persisted identities остаются compatibility obligation; подготовленный
проект не разрешает переписать старый установленный корень или удалить историю.

### Два target для защищённого поколения

[ADR-0119](../../../docs/adr/0119-bind-protected-endpoint-generation-to-release.md)
требует две свежие opaque authorizations: executable и
`ardents/linux-amd64/protected-endpoint`. Composition удерживает одни frozen
metadata, local facts и reference time для обеих evaluation. Второй результат
`no-update` после первого commit всё равно требует настоящей проверки.
Installation сравнивает Targets floors/digest, release identity/version,
platform/architecture/environment/Network, descriptor и actual resource bytes.
Release не устанавливает ресурсы и не объявляет готовность по одному target.
Не объединять Enrollment, Release и Installation в общий root или aggregate.

### Механизмы и платформы

Переносимые правила: offline envelope, target identity, policy, floors,
immutable authorization и operation lifecycle. Native adapters нужны для
exclusive locking, открытия файлов, atomic publication и durable flush.
Суффикс Linux у простого наблюдения floors не является обоснованием зависимости.
Поддержка durable adapter доказывается actual reopen/crash/uncertainty тестами;
компиляция или переносимый parser не квалифицируют filesystem и installed ACL.
Не использовать пустой успешный flush как доказательство одинаковой durability
на разных ОС. Отсутствие выбранного механизма означает явный отказ.

Reopen под native lease повторно flush-ит точные файлы current generation и
их directory chain, затем перепроверяет floors. Чтение filesystem cache не
устраняет uncertainty прежнего владельца. Процессные проверки прерывают запись
до rename stage, после публикации generation, после current и после его flush;
это доказательство process recovery, не потери питания или storage hardware.

Начать с одного cohesive package; разделять файлы по verification pipeline,
metadata authentication, target/policy, authorization, history и native store
lifecycle. Подпакет допустим только при самостоятельной обязанности, малом
Interface, real caller и полном registry. Не переносить десятки коротких
файлов или private test seams автоматически ради сходства с predecessor.

### Исторические наблюдения о прежнем Release

Ниже зафиксированы наблюдения из исторической проверки удалённого
исходника. Они объясняют требования к проверкам действующего Release:

- `internal/domain/release/store_persist.go`: ReadFloors возвращает пустые floors при
  отсутствующем `current`; Open вызывает эту проверку после подготовки
  generations. Новый тест обязан отличать fresh root от retained generations
  с потерянным pointer и доказать отказ без нового initial trust.
- `internal/domain/release/store_lease.go` и `store_persist.go`: filesystem lease
  исключает второго opener, но mutable `closed` и read/commit/Close не имеют
  общей in-process сериализации. Проверить overlapping evaluation, queued
  cancellation и Close во время I/O; lease возвращается только после join.
- `internal/domain/release/evaluate.go` и `tuf_client.go`: context проверяется в начале
  metadata workflow, но перед успешным authorize нет отдельного исходного
  context guard. Требуются causal cancellation controls перед commit и перед
  handoff, с сохранением committed floors после поздней отмены.
- `internal/domain/release/evaluate.go`: incompatible outcome выбирается по substring.
  Новый контракт ошибок должен сохранять typed cause независимо от сообщения.
- `internal/domain/release/store_staging.go`: cleanup использует prefix и RemoveAll.
  В новом owner чужой или malformed residue не становится разрешением
  удаления; exact bounded writer forms и committed history проверяются до
  mutation. Recovery не выбирает произвольное поколение по имени или mtime.

### Реальный consumer и приёмка

Новый offline consumer в `cmd/ardents-next` передаёт реальные подтверждённые
Enrollment bytes для первого запроса, отдельный Release root и явные local
facts. Он вызывает настоящий verifier, закрывает его с сохранением ошибок
и выводит bounded outcome без raw metadata/history. Первый consumer проверяет
реальное принятие/отказ и durable reopen; он не запускает artifact и не
заменяет Installation или qualified Execution успешной заглушкой.

Consumer сравнивает подтверждённую platform с фактическими GOOS/GOARCH до
открытия history. Подтверждённые static companions, включая точные `.socket`
имена и headless Node/Custody pair, не становятся metadata; суффиксы берутся
из подтверждённой platform. Переносимая проверка полного 27-entry inventory
проходит через настоящие Enrollment и Release. Собранный consumer проверяет
свою native platform; Linux дополнительно проходит защищённый inventory.
Подписанный комплект для чужой platform отказывает до создания history.

Independent signed fixtures пересекают публичный verification Interface.
Обязательны: genuine signature success, threshold/signature/expiry отказ,
Root rotation/reopen, rollback и same-version conflict, actual byte/local
substitution, dual-target coherence и изменённый generation при прежнем
executable, mutation isolation, bounds и original cancellation. Каждая
критическая ordering check получает causal red control. Durable tests
проверяют interrupted publication, missing pointer, foreign residue,
uncertain flush, concurrent open и join-before-lease-release на выбранных ОС.

Final acceptance включает новый command и все затронутые новые домены,
architecture/profile/static/race, обязательные quick/check и normal hooks,
source-matched scoped commit/push в dev и owner-map reconciliation.
Это Release acceptance, не installed/Service/privacy qualification.
Genuine opaque Route delivery потребляет существующий artifact/startup
компонент Installation и настоящие Execution, Publication и Connection.
Это не требует предварительного закрытия полной Installation: полный Route
принимается с genuine Connection consumer, а полная installed acceptance
следует за интегрированным Service по условиям [#497](https://github.com/dianabuilds/ardents-network/issues/497).
Отдельный Release pass не закрывает Route.
