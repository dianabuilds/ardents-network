# Service Publication

Go-пакет проверяет публичные Credential и Publication v3: подписи Authority и
Instance, точный Target/Network, validity и отдельные права чтения и публикации.
Отдельный `durable` владеет исключительным v3 root, canonical floor и
восстановлением подписанного public record. Настоящая команда
`ardents-next publication prepare-root` возвращает проверенную public history;
она не восстанавливает private Instance или accepting readiness. Отдельный
`runtime` содержит live qualified Publisher и настоящие command consumers.
Он связывает accepting registration с private recipient, удерживает историю
принятых delivery nonce и передаёт проверенный запрос отдельному Connection.
Публичный proof сам по себе не предоставляет эти живые полномочия.

Pure `publication` владеет единым canonical v3 request/response codec,
commitment, unsigned fixed-purpose Credential и Publication transcripts и
exact verification для настоящих Custody и Instance consumers. Public verification не выдаёт
private signing, current validity или readiness authority.

`instance` генерирует host key и владеет исходным public request, принятием
внешнего подписанного response и durable terminal states. Команды
`publication instance-initialize`, `instance-request` и `instance-accept`
возвращают только public input/result. Native private custody доступен на Linux и macOS;
остальные платформы отказывают до key/filesystem effects. Это не qualification
Service host. Отдельный private binding сверяет настоящий durable owner,
удерживает его reservation до Close и повышает floor перед consumed redaction.
Приватный ключ остаётся только у исходного volatile binding; reopen не возвращает
signer. Подпись public Publication требует настоящего REGISTER receipt и сохраняет
bytes exact retry. Instance передаёт чистому codec проверенный Credential и
исходный ACK, сохраняет у себя подпись и завершение. Эти механизмы
проверяются вместе с настоящей регистрацией. Public preparation команды
не запускают accepting Publisher или Descriptor Store ACK. Generic signer и
Authority key не выдаются.

После снятия публикации и наступления подписанного `NotAfter` владелец
явно вызывает `publication instance-successor` для прежних Instance и
Publication. При расходовании поколения Instance сохраняет хеш пары путей.
Старый Consumed без такой привязки остаётся закрытым. Для нового ключа
сохраняются только публичные запрос и ответ предыдущей выдачи вместе с
новым состоянием. Оба корня закрыты для конкурирующего владельца на время
перехода. Повтор с тем же интервалом возвращает тот же запрос.
После отдельного подтверждения в Custody команда `instance-accept` требует
третьим аргументом корень Publication. Она проверяет прежнюю Authority,
Target, Network и рост поколения. Следующая публикация повторно сверяет
историю и расходует новое поколение. [Порядок команд и ограничения](../../../docs/technical/endpoint-service-runtime.md#service-credential-and-publication-limit).

Исходный binding также сохраняет точный public record/current через свой
consumed durable reservation. Sync staging link, record/staging directory,
renamed generation и current pointer/root предшествуют успешному результату;
неоднозначная запись закрывает дальнейшие receipts до reopen. Close удаляет
pointer перед record с обоими directory barriers, сохраняя floor. Instance
создаёт отдельный volatile X25519 recipient для строго возрастающей настоящей
ревизии; максимум два удерживаемых владельца. Подпись canonical Descriptor
использует codec Reachability и исходный Instance key, сохраняя байты и ключ
при exact retry. Подпись Descriptor сама по себе не является принимающей парой
или настоящим Store ACK.

`runtime` удерживает исходную qualified snapshot operation и единственный
Instance lifetime borrow. `execution route-holder` с `holder.publication` и
Domain4 Route plan потребляет `publication-open/publish/refresh/link/withdraw`.
Два prefixes заимствуют одну Entry selection и общий Hosting budget. Реальный
REGISTER и Source Descriptor exchange предшествуют current transition; Link
проверяет точные live факты. Scheduler использует creation+300s, overlap не более
60s, capacity два и неизменный exact retry. Приватное открытие capsule сверяет
исходную registration и acknowledged Descriptor; accepted nonce остаётся
удержанным после последующего отказа RESULT, JOIN или Service TLS.
`NextStream` передаёт аутентифицированный поток через исходные
Source/Responder и квалифицированную Execution operation. Connection владеет
Service TLS, Continuity, ordered bytes и логическим восстановлением;
Publication завершает его пользователей до освобождения private binding.
Native, race, timing и installed профили и пределы их доказательств принадлежат
[testing](../../../docs/development/testing.md) и
[Service contract](../../../docs/technical/endpoint-service-runtime.md).

**Вопрос домена:** какой авторизованный Service Instance сейчас принимает работу?

**Входит:** поколение и материал Instance по назначению, ревизия публикации,
текущая/подготавливаемая/предыдущая пара регистраций, приватный получатель,
защита от повторов, готовность, обновление и отзыв публикации.

**Не входит:** корневая подпись Credential, транспорт Route, история конфликтов
Descriptor Store, восстановление Connection, изменение Job и очистка worker.

**Состояние и завершение:** перестать принимать новые операции, завершить свои
регистрации и получателей, стереть приватный материал. Поздний ACK не возрождает
поколение. ACK регистрации и ACK Descriptor Store — разные основания готовности.

**Соседи:** Execution предоставляет точную живую операцию; Route — регистрацию
и непрозрачную доставку; Reachability — размещение Descriptor. Custody сохраняет
корневые полномочия; runtime-ключ Instance не превращается в корневую власть.

**Где искать обязанности.** `instance/request_preparation.go` открывает и
закрывает исходный root ради публичного запроса. `service_request.go` задаёт
формат запроса и ответа, `public_proof.go` собирает и проверяет подписываемые
байты. `instance/publication_record.go` владеет подписью по исходному REGISTER.
Принимающие слоты и их история принадлежат Route.

**Основа:** [Service](../../../docs/technical/endpoint-service-runtime.md),
[reachability](../../../docs/technical/private-reachability.md),
[карта доменов](../../../docs/development/domain-map.md).
