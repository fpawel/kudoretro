package i18n

import (
	"sort"
	"strings"
)

type Entry struct {
	Key          string
	Russian      string
	English      string
	RussianFew   string
	RussianMany  string
	EnglishOther string
}

const languageEnglish = "en"

// Catalog contains the Russian and English text used across the application.
var (
	Catalog = []Entry{
		{Key: "nav.main", Russian: "Основная навигация", English: "Main navigation"},
		{Key: "nav.teams", Russian: "Команды", English: "Teams"},
		{Key: "nav.members", Russian: "Участники", English: "Members"},
		{Key: "nav.action_items", Russian: "Договорённости", English: "Action items"},
		{Key: "nav.privacy", Russian: "О приватности", English: "Privacy"},
		{Key: "nav.theme", Russian: "Переключить тему", English: "Switch theme"},
		{Key: "nav.logout", Russian: "Выйти", English: "Sign out"},
		{Key: "nav.notifications", Russian: "Уведомления", English: "Notifications"},
		{Key: "auth.password", Russian: "Пароль", English: "Password"},
		{Key: "auth.sign_in", Russian: "Войти", English: "Sign in"},
		{Key: "auth.recovery", Russian: "Восстановление доступа", English: "Account recovery"},
		{Key: "auth.forgot_password", Russian: "Забыли пароль?", English: "Forgot password?"},
		{Key: "auth.activate_account", Russian: "Активировать учётную запись", English: "Activate account"},
		{Key: "auth.sign_in_title", Russian: "Вход", English: "Sign in"},
		{Key: "auth.choose_team", Russian: "Выберите команду", English: "Choose a team"},
		{Key: "auth.signed_in_as", Russian: "Вы вошли как", English: "Signed in as"},
		{Key: "auth.open_team", Russian: "Открыть команду", English: "Open team"},
		{Key: "auth.back_to_sign_in", Russian: "Вернуться ко входу", English: "Back to sign in"},
		{Key: "auth.activate", Russian: "Активировать", English: "Activate"},
		{Key: "auth.activation_code", Russian: "Код активации", English: "Activation code"},
		{Key: "auth.email_code", Russian: "Код из письма", English: "Email code"},
		{Key: "auth.recover_password", Russian: "Восстановить пароль", English: "Reset password"},
		{Key: "auth.new_password", Russian: "Новый пароль", English: "New password"},
		{Key: "auth.repeat_password", Russian: "Повторите пароль", English: "Repeat password"},
		{Key: "auth.save_password", Russian: "Сохранить пароль", English: "Save password"},
		{Key: "auth.send_code", Russian: "Отправить код", English: "Send code"},
		{Key: "auth.password_hint", Russian: "Не короче 12 символов и не из списка распространённых паролей.", English: "Use at least 12 characters and avoid common passwords."},
		{Key: "profile.title", Russian: "Профиль", English: "Profile"},
		{Key: "profile.photo", Russian: "Фото профиля", English: "Profile photo"},
		{Key: "profile.edit_photo", Russian: "Изменить фото", English: "Change photo"},
		{Key: "profile.delete_photo_confirm", Russian: "Удалить фото?", English: "Delete photo?"},
		{Key: "profile.delete_photo", Russian: "Удалить фото", English: "Delete photo"},
		{Key: "profile.crop_area", Russian: "Область обрезки. Стрелки перемещают фото, плюс и минус меняют масштаб.", English: "Crop area. Use the arrow keys to move the photo and plus or minus to zoom."},
		{Key: "profile.crop_photo", Russian: "Подгонка фото профиля", English: "Profile photo crop"},
		{Key: "profile.scale", Russian: "Масштаб", English: "Zoom"},
		{Key: "profile.fit_photo", Russian: "Вписать целиком по короткой стороне", English: "Fit the whole image by its shorter side"},
		{Key: "profile.upload_photo", Russian: "Загрузить фото", English: "Upload photo"},
		{Key: "profile.name", Russian: "Имя", English: "Name"},
		{Key: "profile.current_email", Russian: "Текущий email", English: "Current email"},
		{Key: "profile.new_email", Russian: "Новый email", English: "New email"},
		{Key: "profile.current_password", Russian: "Текущий пароль", English: "Current password"},
		{Key: "profile.send_confirmation", Russian: "Отправить ссылку подтверждения", English: "Send confirmation link"},
		{Key: "profile.email_change_help", Russian: "Новый адрес начнёт действовать после подтверждения по ссылке. Старый адрес останется для входа до этого момента.", English: "The new address takes effect after you confirm the link. You can keep signing in with the old address until then."},
		{Key: "page.back", Russian: "Назад", English: "Back"},
		{Key: "privacy.boundaries", Russian: "Границы анонимности", English: "Limits of anonymity"},
		{Key: "privacy.before_reveal", Russian: "До раскрытия участники и администратор команды не видят, кто написал карточку или kudos. Во время голосования каждый видит только свои голоса. После завершения все видят итоги, но не то, кто за что голосовал. Получатели kudos и состав команды видны; ведущий и администратор также видят, кто закончил голосование.", English: "Before entries are revealed, participants and team admins cannot see who wrote a card or sent kudos. During voting, each person sees only their own votes. After voting, everyone can see the results but not who voted for what. The team roster and kudos recipients are visible; facilitators and admins can also see who has finished voting."},
		{Key: "privacy.password_reset", Russian: "Если вы сбросили пароль, свои прежние карточки и kudos до раскрытия вы уже не сможете изменить или удалить, а свои голоса не сможете снять. Писать новые записи можно как обычно. Если пароль сброшен во время голосования, уже поданные голоса учитываются, но доголосовать в этом раунде нельзя.", English: "After a password reset, you cannot edit or delete your earlier cards and kudos before reveal, or remove your votes. You can still add new entries. If you reset your password during voting, your submitted votes still count, but you cannot cast more votes in that round."},
		{Key: "privacy.retrospective_data", Russian: "Чтение базы, резервных копий и логов задним числом не раскрывает авторов карточек и kudos: после завершения раунда голоса и реакции остаются только в виде сумм. Подробнее это описано в", English: "Reading the database, backups, and logs later does not reveal who wrote cards or sent kudos. After a round, only vote and reaction totals remain. See"},
		{Key: "privacy.active_operator", Russian: "Но анонимность не защищает от человека с root-доступом к серверу: он может подменить приложение или JavaScript, читать память процесса, перехватить пароль при входе и получить личный ключ. Хэш или номер сборки, который показывает сервер, ничего не доказывает, потому что подменённый сервер может показать любое значение. Поэтому сервер должна держать сама команда.", English: "Anonymity does not protect against someone with root access to the server. They can replace the app or its JavaScript, read process memory, intercept passwords at sign-in, and get the personal key. A hash or build number shown by the server proves nothing because a modified server can show any value. The team should run the server itself."},
		{Key: "action_items.title", Russian: "Договорённости", English: "Action items"},
		{Key: "action_items.responsible", Russian: "Ответственный:", English: "Owner:"},
		{Key: "action_items.empty_open", Russian: "Нет открытых договорённостей.", English: "There are no open action items."},
		{Key: "action_items.empty_done", Russian: "Выполненных договорённостей пока нет.", English: "There are no completed action items yet."},
		{Key: "action_items.empty_all", Russian: "У команды пока нет договорённостей.", English: "The team has no action items yet."},
		{Key: "action_items.uncheck", Russian: "Снять отметку «Выполнено»", English: "Mark as not done"},
		{Key: "action_items.mark_done", Russian: "Отметить выполненной", English: "Mark as done"},
		{Key: "action_items.save", Russian: "Сохранить", English: "Save"},
		{Key: "action_items.previous", Russian: "С прошлых ретро", English: "From previous retrospectives"},
		{Key: "action_items.all", Russian: "Все договорённости", English: "All action items"},
		{Key: "action_items.text", Russian: "Текст договорённости", English: "Action item text"},
		{Key: "action_items.short", Russian: "Договорённость", English: "Action item"},
		{Key: "action_items.no_owner", Russian: "Без ответственного", English: "No owner"},
		{Key: "action_items.archived_owner", Russian: "Участник не в активном составе", English: "Member is not active"},
		{Key: "action_items.archived", Russian: "в архиве)", English: "archived)"},
		{Key: "action_items.done", Russian: "Выполнено", English: "Done"},
		{Key: "action_items.open", Russian: "Открыта", English: "Open"},
		{Key: "action_items.empty_board", Russian: "Пока нет договорённостей", English: "No action items yet"},
		{Key: "action_items.new", Russian: "Новая договорённость", English: "New action item"},
		{Key: "action_items.add", Russian: "Добавить договорённость", English: "Add action item"},
		{Key: "cards.add", Russian: "Добавить карточку", English: "Add a card"},
		{Key: "cards.more", Russian: "Можно ещё", English: "Remaining"},
		{Key: "cards.limit", Russian: "Лимит колонки исчерпан", English: "Column limit reached"},
		{Key: "kudos.send", Russian: "Отправить kudos", English: "Send kudos"},
		{Key: "kudos.reason", Russian: "За что", English: "For what"},
		{Key: "kudos.reason_help", Russian: "За что отметить человека", English: "What would you like to recognize?"},
		{Key: "kudos.limit", Russian: "Лимит kudos исчерпан", English: "Kudos limit reached"},
		{Key: "current_retro.title", Russian: "Текущее ретро", English: "Current retrospective"},
		{Key: "current_retro.collected", Russian: "Собрано", English: "Collected"},
		{Key: "current_retro.facilitator", Russian: "Ведёт", English: "Facilitator"},
		{Key: "current_retro.open_board", Russian: "Открыть доску", English: "Open board"},
		{Key: "votes.remove", Russian: "Убрать голос", English: "Remove vote"},
		{Key: "votes.like", Russian: "Нравится", English: "Like"},
		{Key: "entry.card_text", Russian: "Текст карточки", English: "Card text"},
		{Key: "entry.edit_card", Russian: "Изменить карточку", English: "Edit card"},
		{Key: "entry.delete_card_confirm", Russian: "Удалить карточку?", English: "Delete this card?"},
		{Key: "entry.delete_card", Russian: "Удалить карточку", English: "Delete card"},
		{Key: "entry.edit_action_item", Russian: "Изменить договорённость", English: "Edit action item"},
		{Key: "entry.delete_action_item_confirm", Russian: "Удалить договорённость?", English: "Delete this action item?"},
		{Key: "entry.delete_action_item", Russian: "Удалить договорённость", English: "Delete action item"},
		{Key: "entry.edit_kudos", Russian: "Изменить kudos", English: "Edit kudos"},
		{Key: "entry.delete_kudos_confirm", Russian: "Удалить kudos?", English: "Delete this kudos?"},
		{Key: "entry.delete_kudos", Russian: "Удалить kudos", English: "Delete kudos"},
		{Key: "entry.delete", Russian: "Удалить запись", English: "Delete entry"},
		{Key: "board.columns", Russian: "Колонки ретроспективы", English: "Retrospective columns"},
		{Key: "board.remaining", Russian: "осталось", English: "left"},
		{Key: "board.empty", Russian: "Пока ничего нет", English: "Nothing here yet"},
		{Key: "board.empty_column", Russian: "В эту колонку ничего не написали", English: "No one added anything to this column"},
		{Key: "board.empty_kudos", Russian: "в этом ретро никто не отправил", English: "no one sent kudos in this retrospective"},
		{Key: "board.new_retro_title", Russian: "Новое ретро", English: "New retrospective"},
		{Key: "board.vote_count", Russian: "Голоса", English: "Votes"},
		{Key: "board.reactions", Russian: "Реакции", English: "Reactions"},
		{Key: "board.remove_reaction", Russian: "Убрать реакцию", English: "Remove reaction"},
		{Key: "board.add_reaction", Russian: "Поставить реакцию", English: "Add reaction"},
		{Key: "board.pick_reaction", Russian: "Выбрать реакцию", English: "Choose a reaction"},
		{Key: "board.open_reaction_picker", Russian: "Добавить реакцию", English: "Add a reaction"},
		{Key: "board.group_drag", Russian: "Перетащить группу", English: "Move group"},
		{Key: "board.untitled", Russian: "Без названия", English: "Untitled"},
		{Key: "board.group_title", Russian: "Название группы", English: "Group title"},
		{Key: "board.save_group_title", Russian: "Сохранить название", English: "Save group title"},
		{Key: "roster.actions", Russian: "Действия", English: "Actions"},
		{Key: "roster.admin", Russian: "админ", English: "admin"},
		{Key: "roster.edit_name", Russian: "Изменить имя", English: "Edit name"},
		{Key: "roster.member_name", Russian: "Имя участника", English: "Member name"},
		{Key: "roster.save_name", Russian: "Сохранить имя", English: "Save name"},
		{Key: "roster.cancel_name", Russian: "Отменить изменение имени", English: "Cancel name change"},
		{Key: "roster.revoke_admin", Russian: "Снять права администратора", English: "Remove admin rights"},
		{Key: "roster.make_admin", Russian: "Сделать администратором", English: "Make admin"},
		{Key: "roster.archive", Russian: "Архивировать", English: "Archive"},
		{Key: "roster.active_title", Russian: "Активные участники (", English: "Active members ("},
		{Key: "roster.no_active", Russian: "Нет активных участников", English: "No active members"},
		{Key: "roster.no_members", Russian: "Участников ещё нет", English: "No members yet"},
		{Key: "roster.archive_title", Russian: "Архив (", English: "Archived ("},
		{Key: "roster.account_archived", Russian: "Учётная запись архивирована", English: "Account archived"},
		{Key: "retros.all", Russian: "Все ретро", English: "All retrospectives"},
		{Key: "retros.create", Russian: "Создать ретро", English: "Create retrospective"},
		{Key: "retros.title", Russian: "Название", English: "Title"},
		{Key: "retros.created", Russian: "Создано", English: "Created"},
		{Key: "retros.phase", Russian: "Фаза", English: "Phase"},
		{Key: "retros.none", Russian: "Ретро ещё нет.", English: "There are no retrospectives yet."},
		{Key: "retros.ask_admin", Russian: "Попросите администратора создать первое.", English: "Ask an administrator to create the first one."},
		{Key: "kudos.to", Russian: "Кому", English: "To"},
		{Key: "kudos.choose_recipient", Russian: "Выберите, кого отметить", English: "Choose someone to recognize"},
		{Key: "kudos.search_name", Russian: "Найти по имени", English: "Find by name"},
		{Key: "kudos.none_found", Russian: "Ничего не найдено", English: "No matches found"},
		{Key: "phase.steps", Russian: "Этапы ретро", English: "Retrospective stages"},
		{Key: "kudos.own_visible", Russian: "Ваши kudos · видно только вам", English: "Your kudos · only you can see these"},
		{Key: "facilitator.label", Russian: "Ведёт", English: "Facilitator"},
		{Key: "facilitator.change", Russian: "Сменить ведущего", English: "Change facilitator"},
		{Key: "facilitator.confirm", Russian: "Вы перестанете вести это ретро", English: "You will no longer facilitate this retrospective"},
		{Key: "facilitator.current", Russian: "Текущий ведущий", English: "Current facilitator"},
		{Key: "member.add_title", Russian: "Добавить участников", English: "Add members"},
		{Key: "results.title", Russian: "Итоги", English: "Results"},
		{Key: "results.copy", Russian: "Скопировать итоги", English: "Copy results"},
		{Key: "results.download", Russian: "Скачать .md", English: "Download .md"},
		{Key: "results.highlights", Russian: "Главные темы", English: "Highlights"},
		{Key: "results.votes", Russian: "Голосов:", English: "Votes:"},
		{Key: "results.empty_highlights", Russian: "Нет карточек и тем с голосами.", English: "There are no cards or themes with votes."},
		{Key: "results.sprint_kudos", Russian: "Kudos спринта", English: "Sprint kudos"},
		{Key: "results.vote_total", Russian: "Голоса в голосовании:", English: "Votes cast:"},
		{Key: "results.kudos_total", Russian: "Сообщений kudos:", English: "Kudos messages:"},
		{Key: "results.empty_kudos", Russian: "Пока нет kudos.", English: "No kudos yet."},
		{Key: "results.empty_action_items", Russian: "Пока нет договорённостей.", English: "No action items yet."},
		{Key: "phase.collect_progress", Russian: "Написали", English: "Contributed"},
		{Key: "phase.collect_aria", Russian: "Написали участников", English: "Contributors"},
		{Key: "phase.cards", Russian: "Карточек", English: "Cards"},
		{Key: "phase.grouping_hint", Russian: "Перетаскивайте карточки, чтобы объединить их", English: "Drag cards together to group them"},
		{Key: "phase.voting_progress", Russian: "Закончили", English: "Finished"},
		{Key: "phase.voting_aria", Russian: "Закончили голосование", English: "Finished voting"},
		{Key: "phase.not_done", Russian: "Кто ещё не закончил (", English: "Still voting ("},
		{Key: "phase.open_items", Russian: "Открытых договорённостей:", English: "Open action items:"},
		{Key: "phase.reveal_confirm", Russian: "Завершить сбор и раскрыть карточки?", English: "End collection and reveal the cards?"},
		{Key: "phase.reveal", Russian: "Раскрыть карточки", English: "Reveal cards"},
		{Key: "phase.start_voting_confirm", Russian: "Начать голосование?", English: "Start voting?"},
		{Key: "phase.votes_per_column", Russian: "Голосов на колонку", English: "Votes per column"},
		{Key: "phase.start_voting", Russian: "Начать голосование", English: "Start voting"},
		{Key: "phase.done", Russian: "Вы закончили", English: "You are done"},
		{Key: "phase.return_voting", Russian: "Вернуться к голосованию", English: "Return to voting"},
		{Key: "phase.return", Russian: "Вернуться", English: "Return"},
		{Key: "phase.i_am_done", Russian: "Я закончил", English: "I'm done"},
		{Key: "phase.finish_voting_confirm", Russian: "Завершить голосование?", English: "Finish voting?"},
		{Key: "phase.finish_voting", Russian: "Завершить голосование", English: "Finish voting"},
		{Key: "phase.finish_discussion_confirm", Russian: "Обсуждение завершится, договорённости и доска станут доступны только для чтения.", English: "Discussion will end, and the action items and board will become read-only."},
		{Key: "phase.finish_discussion", Russian: "Завершить обсуждение", English: "Finish discussion"},
		{Key: "member.add", Russian: "Добавить", English: "Add"},
		{Key: "member.add_intro", Russian: "Добавьте одного или нескольких участников в ростер.", English: "Add one or more members to the roster."},
		{Key: "member.list", Russian: "Список участников", English: "Member list"},
		{Key: "member.format", Russian: "Формат строки: Имя &lt;email@example.com&gt;", English: "Line format: Name &lt;email@example.com&gt;"},
		{Key: "error.form", Russian: "Проверьте данные формы и попробуйте ещё раз.", English: "Check the form and try again."},
		{Key: "error.forbidden", Russian: "Недостаточно прав для этого действия.", English: "You do not have permission to do this."},
		{Key: "error.not_found", Russian: "Не найдено. Обновите страницу и попробуйте ещё раз.", English: "Not found. Refresh the page and try again."},
		{Key: "error.reload", Russian: "Не удалось сохранить. Обновите страницу и попробуйте ещё раз.", English: "Could not save. Refresh the page and try again."},
		{Key: "common.cancel", Russian: "Отмена", English: "Cancel"},
		{Key: "common.confirm", Russian: "Подтвердить", English: "Confirm"},
		{Key: "common.owner", Russian: "Ответственный", English: "Owner"},
		{Key: "common.archive", Russian: "Архивировать участника?", English: "Archive member?"},
		{Key: "common.archive_body", Russian: "потеряет доступ к KudoRetro.", English: "will lose access to KudoRetro."},
		{Key: "common.archive_email", Russian: "Email участника будет удалён из ростера.", English: "The member's email will be removed from the roster."},
		{Key: "common.archive_facilitator", Russian: "Ведёт ретро, которые ещё не завершены. После архивации смените ведущего на доске каждого из них, это может сделать админ.", English: "This member facilitates unfinished retrospectives. After archiving, an admin can assign a new facilitator on each board."},
		{Key: "common.archive_confirm", Russian: "Подтвердить архивирование", English: "Confirm archive"},
		{Key: "common.email_confirm_title", Russian: "Подтверждение нового email", English: "Confirm new email"},
		{Key: "common.new_address", Russian: "Новый адрес:", English: "New address:"},
		{Key: "common.team", Russian: "Команда", English: "Team"},
		{Key: "common.admin", Russian: "Администратор", English: "Administrator"},
		{Key: "common.membership_admin", Russian: "(Администратор)", English: "(Administrator)"},
		{Key: "common.email_changed", Russian: "Email изменён. Войдите снова с новым адресом.", English: "Email changed. Sign in again with your new address."},
		{Key: "common.noted", Russian: "(уже отмечен)", English: "(already recognized)"},
		{Key: "common.private_only", Russian: "Видно только вам", English: "Only you can see this"},
		{Key: "common.private_empty", Russian: "Видно только вам: пока пусто", English: "Only you can see this: nothing here yet"},
		{Key: "common.my_kudos_empty", Russian: "Ваши kudos · видно только вам: пока пусто", English: "Your kudos · only you can see these: nothing here yet"},
		{Key: "common.my_cards", Russian: "Ваши карточки", English: "Your cards"},
		{Key: "common.phase_collect", Russian: "Сбор", English: "Collecting"},
		{Key: "common.phase_grouping", Russian: "Группировка", English: "Grouping"},
		{Key: "common.phase_voting", Russian: "Голосование", English: "Voting"},
		{Key: "common.phase_discussion", Russian: "Обсуждение", English: "Discussion"},
		{Key: "common.phase_results", Russian: "Итоги", English: "Results"},
		{Key: "common.kudos_text", Russian: "Текст kudos", English: "Kudos text"},
		{Key: "common.remove_group", Russian: "Убрать из группы", English: "Remove from group"},
		{Key: "common.email_invalid", Russian: "Ссылка недействительна", English: "This link is invalid"},
		{Key: "common.file_too_large", Russian: "Файл слишком большой", English: "The file is too large"},
		{Key: "common.crop_failed", Russian: "Не удалось применить выбранную область", English: "Could not apply the selected crop area"},
		{Key: "common.email_in_use", Russian: "Этот адрес уже используется", English: "This email address is already in use"},
		{Key: "common.password_wrong", Russian: "Текущий пароль неверен", English: "The current password is incorrect"},
		{Key: "common.password_invalid", Russian: "Неверный email или пароль", English: "Incorrect email or password"},
		{Key: "hint.privacy", Russian: "Как устроена анонимность в ретро.", English: "Learn how anonymity works in retrospectives."},
		{Key: "hint.members", Russian: "Открыть управление составом команды.", English: "Manage the team roster."},
		{Key: "hint.action_items", Russian: "Посмотреть открытые и выполненные договорённости команды.", English: "View the team's open and completed action items."},
		{Key: "hint.theme", Russian: "Изменить светлое или тёмное оформление.", English: "Switch between light and dark themes."},
		{Key: "hint.retro_create", Russian: "Открыть форму нового ретро.", English: "Open the new retrospective form."},
		{Key: "hint.facilitator", Russian: "Участник, который проводит это ретро.", English: "The member facilitating this retrospective."},
		{Key: "hint.facilitator_change", Russian: "Выбрать другого активного участника.", English: "Choose another active member."},
		{Key: "hint.collection_progress", Russian: "Сколько участников уже добавили записи.", English: "How many members have added entries."},
		{Key: "hint.voting_progress", Russian: "Сколько участников завершили голосование.", English: "How many members have finished voting."},
		{Key: "hint.discussion_progress", Russian: "Сколько пунктов уже записано в этом ретро.", English: "How many action items have been recorded."},
		{Key: "hint.grouping_progress", Russian: "Переместите карточки в темы перед голосованием.", English: "Move cards into themes before voting."},
		{Key: "hint.voting_not_done", Russian: "Показать участников, которые ещё голосуют.", English: "Show members who are still voting."},
		{Key: "hint.previous_action_items", Russian: "Посмотреть незакрытые пункты из прошлых ретро.", English: "View unfinished items from previous retrospectives."},
		{Key: "hint.new_retro", Russian: "Создать следующее ретро с тем же ведущим и колонками.", English: "Create the next retrospective with the same facilitator and columns."},
		{Key: "hint.copy_results", Russian: "Поместить итоги в буфер обмена в формате Markdown.", English: "Copy the results as Markdown to the clipboard."},
		{Key: "hint.download_results", Russian: "Сохранить итоги файлом Markdown.", English: "Save the results as a Markdown file."},
		{Key: "hint.add_action_item", Russian: "Сохранить новый пункт для команды.", English: "Add a new item for the team."},
		{Key: "hint.add_member", Russian: "Открыть форму добавления в команду.", English: "Open the form to add team members."},
		{Key: "hint.member_name_edit", Russian: "Открыть поле имени в строке участника.", English: "Edit the member's name in this row."},
		{Key: "hint.member_name_save", Russian: "Применить новое имя участника.", English: "Save the member's new name."},
		{Key: "hint.member_name_cancel", Russian: "Закрыть поле без сохранения.", English: "Close the field without saving."},
		{Key: "hint.member_archive", Russian: "Убрать участника из активного состава.", English: "Remove the member from the active roster."},
		{Key: "hint.admin_toggle", Russian: "Изменить права управления командой.", English: "Change this member's team admin rights."},
		{Key: "hint.card_delete", Russian: "Удалить эту карточку или сообщение без возможности восстановления.", English: "Permanently delete this card or message."},
		{Key: "hint.entry_edit", Russian: "Открыть текст записи для правки.", English: "Open this entry for editing."},
		{Key: "hint.entry_delete", Russian: "Удалить свою запись без возможности восстановления.", English: "Permanently delete your entry."},
		{Key: "hint.reaction_picker", Russian: "Выбрать реакцию к сообщению kudos.", English: "Choose a reaction for this kudos message."},
		{Key: "hint.vote_count", Russian: "Число голосов, полученных записью.", English: "Votes received by this entry."},
		{Key: "hint.kudos_count", Russian: "Сколько сообщений адресовано этому участнику.", English: "How many kudos messages this member received."},
		{Key: "hint.vote_add", Russian: "Потратить один голос на эту запись.", English: "Spend one vote on this entry."},
		{Key: "hint.vote_remove", Russian: "Вернуть голос в свой бюджет.", English: "Return this vote to your budget."},
		{Key: "hint.vote_disabled", Russian: "Чтобы проголосовать здесь, сначала снимите другой голос.", English: "Remove another vote before voting here."},
		{Key: "hint.last_admin", Russian: "Сначала назначьте другого администратора, затем снимайте права.", English: "Make another member an admin before removing these rights."},
		{Key: "hint.archive_self", Russian: "Нельзя архивировать свою учётную запись.", English: "You cannot archive your own account."},
		{Key: "hint.reaction_count", Russian: "Число реакций этого типа у сообщения.", English: "Number of reactions of this type on the message."},
		{Key: "hint.avatar_delete", Russian: "Убрать текущий аватар профиля.", English: "Remove your current profile photo."},
		{Key: "hint.group_drag", Russian: "Переместить тему в другую колонку.", English: "Move this theme to another column."},
		{Key: "hint.group_title_save", Russian: "Применить новое название темы.", English: "Save the new theme title."},
		{Key: "hint.admin_badge", Russian: "Участник может управлять командой и вести ретро.", English: "This member can manage the team and facilitate retrospectives."},
		{Key: "hint.tab_count", Russian: "Число ваших записей в сборе или общее число после раскрытия.", English: "Your entries during collection or the total after reveal."},
		{Key: "hint.collection_own_count", Russian: "Число ваших карточек и kudos в этой колонке.", English: "Your cards and kudos in this column."},
		{Key: "hint.vote_budget", Russian: "Сколько голосов можно потратить в этой колонке.", English: "How many votes you can spend in this column."},
		{Key: "hint.action_item_status", Russian: "Отметить пункт выполненным или снова открыть его.", English: "Mark the item done or reopen it."},
		{Key: "hint.action_item_readonly", Russian: "Менять его может администратор, ответственный или ведущий ретро.", English: "Only an admin, the owner, or a facilitator can change this."},
		{Key: "hint.collection_counts", Russian: "Общее число карточек и сообщений kudos в этом сборе.", English: "Total cards and kudos messages in this collection."},
		{Key: "privacy.current_key", Russian: "В базе и резервных копиях нет связи между участником и его карточками, kudos и голосами. Эта связь вычисляется из вашего пароля, поэтому защита не сильнее пароля.", English: "The database and backups do not link members to their cards, kudos, or votes. That link is derived from your password, so the protection is only as strong as your password."},
		{Key: "privacy.back", Russian: "← Назад", English: "← Back"},
		{Key: "common.votes_label", Russian: "Голоса в голосовании", English: "Votes cast"},
		{Key: "common.messages_label", Russian: "Сообщений kudos", English: "Kudos messages"},
		{Key: "common.phase_unknown", Russian: "Неизвестный этап", English: "Unknown phase"},
		{Key: "common.archive_self", Russian: "Нельзя архивировать свою учётную запись", English: "You cannot archive your own account"},
		{Key: "common.last_admin", Russian: "В команде должен остаться хотя бы один администратор", English: "The team must have at least one administrator"},
		{Key: "common.code_invalid", Russian: "Код неверный, просрочен или уже использован.", English: "The code is invalid, expired, or already used."},
		{Key: "common.account_already_active", Russian: "Аккаунт уже активирован", English: "The account is already active"},
		{Key: "common.password_too_many_attempts", Russian: "Слишком много попыток, попробуйте позже", English: "Too many attempts. Try again later."},
		{Key: "common.photo_deleted", Russian: "Фото удалено", English: "Photo deleted"},
		{Key: "common.roster_added", Russian: "Добавлено участников: %d", English: "Members added: %d"},
		{Key: "common.language_ru", Russian: "Переключить язык на русский", English: "Switch language to Russian"},
		{Key: "common.language_en", Russian: "Переключить язык на английский", English: "Switch language to English"},
		{Key: "common.member_save_failed", Russian: "Не удалось сохранить имя. Попробуйте ещё раз.", English: "Could not save the name. Try again."},
		{Key: "results.copied", Russian: "Скопировано", English: "Copied"},
		{Key: "results.copy_failed", Russian: "Не удалось скопировать", English: "Could not copy"},
		{Key: "common.empty_kudos_in_retro", Russian: "Kudos в этом ретро никто не отправил", English: "No one sent kudos in this retrospective"},
		{Key: "common.add_card_button", Russian: "+ Добавить карточку", English: "+ Add a card"},
		{Key: "common.voting_done_label", Russian: "✓ Вы закончили", English: "✓ You are done"},
		{Key: "common.demo_member_example", Russian: "Анна Иванова &lt;anna@example.com&gt;", English: "Anna Ivanova &lt;anna@example.com&gt;"},
		{Key: "common.group_action_unknown", Russian: "Группа", English: "Group"},
		{Key: "page.retrospectives_title", Russian: "Ретроспективы · KudoRetro", English: "Retrospectives · KudoRetro"},
		{Key: "hint.retro_phase", Russian: "Показывает, на каком этапе находится это ретро.", English: "Shows the current stage of this retrospective."},
		{Key: "hint.phase_steps", Russian: "Показывают текущий этап и уже пройденные этапы.", English: "Shows the current and completed stages."},
		{Key: "hint.step_collect", Russian: "Участники пишут карточки и kudos, каждый видит только свои.", English: "Members add cards and kudos. Each person sees only their own."},
		{Key: "hint.step_grouping", Russian: "Ведущий и участники объединяют карточки в темы.", English: "The facilitator and members group cards into themes."},
		{Key: "hint.step_voting", Russian: "Участники распределяют голоса между карточками и темами.", English: "Members vote on cards and themes."},
		{Key: "hint.step_discussion", Russian: "Команда обсуждает результаты и записывает договорённости.", English: "The team discusses results and records action items."},
		{Key: "hint.step_results", Russian: "Команда видит результаты и договорённости ретро.", English: "The team reviews the results and action items."},
		{Key: "hint.collection_title", Russian: "Ход сбора", English: "Collection progress"},
		{Key: "hint.vote_remaining_title", Russian: "Осталось голосов", English: "Votes remaining"},
		{Key: "hint.readonly_archive_title", Russian: "Архивирование недоступно", English: "Archiving unavailable"},
		{Key: "hint.last_admin_title", Russian: "Последний администратор", English: "Last administrator"},
		{Key: "hint.phase_grouping", Russian: "Группировка", English: "Grouping"},
		{Key: "roster.confirm_make_prefix", Russian: "Назначить ", English: "Make "},
		{Key: "roster.confirm_make_suffix", Russian: " администратором?", English: " an administrator?"},
		{Key: "roster.confirm_remove_prefix", Russian: "Снять права администратора у ", English: "Remove admin rights from "},
		{Key: "roster.confirm_remove_suffix", Russian: "?", English: "?"},
		{Key: "action_items.filter", Russian: "Фильтр договорённостей", English: "Filter action items"},
		{Key: "action_items.open_plural", Russian: "Открытые", English: "Open"},
		{Key: "action_items.done_plural", Russian: "Выполненные", English: "Completed"},
		{Key: "action_items.all_short", Russian: "Все", English: "All"},
		{Key: "common.admin_rights", Russian: "Права администратора", English: "Administrator rights"},
		{Key: "common.retro_word", Russian: "ретро", English: "retrospective"},
		{Key: "common.retro_word_title", Russian: "Ретро", English: "Retrospective"},
		{Key: "common.of", Russian: " из ", English: " of "},
		{Key: "hint.roster_archive_member", Russian: "Архивировать участника", English: "Archive member"},
		{Key: "hint.roster_count", Russian: "Записей в колонке", English: "Entries in column"},
		{Key: "hint.own_count_title", Russian: "Ваших записей: %d", English: "Your entries: %d"},
		{Key: "hint.collection_counts_title", Russian: "Записи в ретро", English: "Retrospective entries"},
		{Key: "hint.voting_progress_title", Russian: "Ход голосования", English: "Voting progress"},
		{Key: "hint.voting_not_done_title", Russian: "Кто ещё не закончил", English: "Still voting"},
		{Key: "common.action_items_genitive", Russian: "Договорённостей", English: "Action items"},
		{Key: "hint.save", Russian: "Записать изменения.", English: "Save these changes."},
		{Key: "hint.cancel", Russian: "Вернуться без сохранения изменений.", English: "Close without saving changes."},
		{Key: "hint.vote_disabled_title", Russian: "Голоса закончились", English: "No votes left"},
		{Key: "hint.action_item_readonly_title", Russian: "Статус недоступен", English: "Status is read-only"},
		{Key: "hint.admin_title", Russian: "Права администратора", English: "Administrator rights"},
		{Key: "hint.retro_phase_title", Russian: "Фаза ретро", English: "Retrospective phase"},
		{Key: "js.request_error", Russian: "Не удалось выполнить запрос. Обновите страницу и попробуйте ещё раз.", English: "The request failed. Refresh the page and try again."},
		{Key: "js.recipient_required", Russian: "Выберите, кого отметить.", English: "Choose someone to recognize."},
		{Key: "js.recipient_placeholder", Russian: "Выберите, кого отметить", English: "Choose someone to recognize"},
		{Key: "js.recipient_already_noted", Russian: "уже отмечен", English: "already recognized"},
		{Key: "js.copy_shortcut", Russian: "Нажмите Ctrl+C или ⌘C", English: "Press Ctrl+C or ⌘C"},
		{Key: "js.theme_light", Russian: "Светлая тема", English: "Light theme"},
		{Key: "js.theme_dark", Russian: "Тёмная тема", English: "Dark theme"},
		{Key: "js.image_read_error", Russian: "Не удалось прочитать изображение", English: "Could not read the image"},
		{Key: "hint.reaction_add", Russian: "Добавить свою реакцию к сообщению.", English: "Add your reaction to this message."},
		{Key: "hint.reaction_remove", Russian: "Убрать свою реакцию с сообщения.", English: "Remove your reaction from this message."},
		{Key: "error.retro_not_found", Russian: "Не найдено.", English: "Not found."},
		{Key: "error.email_invalid", Russian: "Введите корректный email", English: "Enter a valid email address"},
		{Key: "error.title_length", Russian: "Название должно содержать от 1 до 160 символов", English: "The title must be between 1 and 160 characters"},
		{Key: "error.facilitator_required", Russian: "Выберите активного ведущего", English: "Choose an active facilitator"},
		{Key: "error.active_member_required", Russian: "Выберите активного участника команды.", English: "Choose an active team member."},
		{Key: "error.action_item_deleted", Russian: "Договорённость уже удалена.", English: "This action item has already been deleted."},
		{Key: "error.action_item_permission", Russian: "У вас нет прав менять эту договорённость.", English: "You cannot change this action item."},
		{Key: "error.action_item_unavailable", Russian: "Договорённость больше недоступна. Доска обновлена.", English: "This action item is no longer available. The board has been refreshed."},
		{Key: "error.discussion_finished", Russian: "Обсуждение уже завершено. Доска доступна только для чтения.", English: "Discussion has ended. The board is read-only."},
		{Key: "error.action_item_text", Russian: "Введите текст длиной не больше 500 символов.", English: "Enter text of up to 500 characters."},
		{Key: "error.action_item_limit", Russian: "Можно записать не больше 30 договорённостей", English: "You can add no more than 30 action items."},
		{Key: "error.action_item_owner", Russian: "Этого участника нет в команде, выберите другого", English: "This member is not on the team. Choose someone else."},
		{Key: "error.vote_budget", Russian: "Лимит голосов должен быть от 1 до 10.", English: "The vote limit must be between 1 and 10."},
		{Key: "error.vote_limit", Russian: "Лимит голосов исчерпан.", English: "You have used all available votes."},
		{Key: "error.vote_unavailable", Russian: "Голосование уже недоступно. Доска обновлена.", English: "Voting is no longer available. The board has been refreshed."},
		{Key: "error.refresh_board", Russian: "Обновите страницу доски", English: "Refresh the board"},
		{Key: "error.reaction_unavailable", Russian: "Эту реакцию нельзя поставить на этом сообщении или этапе. Доска обновлена.", English: "This reaction is not available for this message or phase. The board has been refreshed."},
		{Key: "error.entry_unavailable", Russian: "Не удалось удалить запись: она уже недоступна.", English: "Could not delete the entry because it is no longer available."},
		{Key: "error.entry_conflict", Russian: "Не удалось удалить запись из-за конфликта. Обновите доску и попробуйте снова.", English: "Could not delete the entry because it changed. Refresh the board and try again."},
		{Key: "error.reveal_required", Russian: "Удаление записей доступно после раскрытия карточек.", English: "Entries can be removed after the cards are revealed."},
		{Key: "error.name_taken", Russian: "Такое имя уже есть в команде", English: "That name is already used by a team member"},
		{Key: "error.name_length", Russian: "Имя должно содержать от 1 до 100 символов", English: "The name must be between 1 and 100 characters"},
		{Key: "error.member_missing", Russian: "Участник не найден", English: "Member not found"},
		{Key: "error.archive_failed", Russian: "Не удалось архивировать участника", English: "Could not archive the member"},
		{Key: "status.member_archived", Russian: "Участник архивирован", English: "Member archived"},
		{Key: "status.admin_removed", Russian: "Права администратора сняты", English: "Administrator rights removed"},
		{Key: "status.admin_granted", Russian: "Права администратора выданы", English: "Administrator rights granted"},
		{Key: "status.mail_disabled", Russian: "Отправка почты не настроена", English: "Email delivery is not configured"},
		{Key: "status.activation_mail_failed", Russian: "Не удалось отправить письмо активации", English: "Could not send the activation email"},
		{Key: "status.activation_mail_sent", Russian: "Письмо активации отправлено", English: "Activation email sent"},
		{Key: "status.email_change_sent", Russian: "Проверьте новый адрес и перейдите по ссылке из письма.", English: "Check your new address and follow the link in the email."},
		{Key: "error.email_change_in_use", Russian: "Этот адрес уже используется. Запросите смену email ещё раз.", English: "This address is already in use. Request the email change again."},
		{Key: "error.email_change_expired", Russian: "Ссылка недействительна или срок её действия истёк. Запросите смену email ещё раз.", English: "This link is invalid or has expired. Request the email change again."},
		{Key: "error.password_mismatch", Russian: "Пароли не совпадают.", English: "Passwords do not match."},
		{Key: "error.password_minimum", Russian: "Пароль должен содержать не менее 12 символов.", English: "The password must be at least 12 characters long."},
		{Key: "error.password_common", Russian: "Выберите пароль, которого нет в списке распространённых паролей.", English: "Choose a password that is not on the common password list."},
		{Key: "error.too_many_attempts_period", Russian: "Слишком много попыток. Попробуйте позже.", English: "Too many attempts. Try again later."},
		{Key: "status.recovery_generic", Russian: "Если аккаунт существует и активирован, код отправлен на его подтверждённый email.", English: "If the account exists and is active, a code was sent to its confirmed email."},
		{Key: "error.email_send_failed", Russian: "Не удалось отправить письмо. Попробуйте позже.", English: "Could not send the email. Try again later."},
		{Key: "error.image_dimensions", Russian: "Изображение слишком большое по разрешению", English: "The image dimensions are too large"},
		{Key: "error.image_format", Russian: "Этот формат не поддерживается, выберите JPEG, PNG или WebP", English: "This format is not supported. Choose JPEG, PNG, or WebP."},
		{Key: "status.photo_updated", Russian: "Фото обновлено", English: "Photo updated"},
		{Key: "error.kudos_duplicate", Russian: "Вы уже отправили kudos этому участнику в этом ретро.", English: "You have already sent kudos to this member in this retrospective."},
		{Key: "error.kudos_duplicate_other", Russian: "Вы уже отметили этого участника другим kudos.", English: "You have already recognized this member with another kudos message."},
		{Key: "error.kudos_empty", Russian: "Пустой текст нельзя сохранить.", English: "The text cannot be empty."},
		{Key: "error.kudos_rate_limit", Russian: "Подождите 2 секунды перед следующей карточкой или kudos.", English: "Wait 2 seconds before adding another card or kudos."},
		{Key: "error.card_limit", Russian: "Лимит записей для этой колонки исчерпан. Удалите одну из своих записей, чтобы добавить новую.", English: "The column limit is reached. Delete one of your entries before adding another."},
		{Key: "error.retro_entry_limit", Russian: "В ретро достигнут общий лимит записей.", English: "The retrospective has reached its entry limit."},
		{Key: "error.members_empty", Russian: "Введите хотя бы одного участника в формате Имя <email@example.com>", English: "Enter at least one member as Name <email@example.com>"},
		{Key: "error.roster_line", Russian: "укажите строку в формате Имя <email@example.com>", English: "use the format Name <email@example.com>"},
		{Key: "error.roster_email_exists", Russian: "email уже есть в ростере", English: "email is already on the roster"},
		{Key: "error.roster_name_exists", Russian: "такое имя уже есть в команде", English: "that name is already used by a team member"},
		{Key: "error.roster_name_email", Russian: "проверьте имя и email", English: "check the name and email"},
		{Key: "status.member_added_no_email", Russian: "участник добавлен, но письмо активации не отправлено", English: "member added, but the activation email was not sent"},
		{Key: "status.login_email_disabled", Russian: "Вход по email отключён", English: "Email sign-in is disabled"},
		{Key: "page.title_members", Russian: "Участники · KudoRetro", English: "Members · KudoRetro"},
		{Key: "page.title_add_members", Russian: "Добавить участников · KudoRetro", English: "Add members · KudoRetro"},
		{Key: "page.title_new_retro", Russian: "Новое ретро · KudoRetro", English: "New retrospective · KudoRetro"},
		{Key: "page.title_action_items", Russian: "Договорённости · KudoRetro", English: "Action items · KudoRetro"},
		{Key: "page.title_archive", Russian: "Архивировать участника · KudoRetro", English: "Archive member · KudoRetro"},
		{Key: "page.title_profile", Russian: "Профиль · KudoRetro", English: "Profile · KudoRetro"},
		{Key: "page.title_email_confirm", Russian: "Подтверждение email · KudoRetro", English: "Confirm email · KudoRetro"},
		{Key: "page.title_teams", Russian: "Выберите команду · KudoRetro", English: "Choose a team · KudoRetro"},
		{Key: "page.title_privacy", Russian: "О приватности · KudoRetro", English: "Privacy · KudoRetro"},
		{Key: "page.title_results", Russian: "Итоги ретро", English: "Retrospective results"},
		{Key: "common.facilitator", Russian: "Ведущий", English: "Facilitator"},
		{Key: "common.reactions_label", Russian: "реакции", English: "reactions"},
		{Key: "common.group_label", Russian: "группа", English: "group"},
		{Key: "common.date_label", Russian: "Дата", English: "Date"},
		{Key: "common.theme_fallback", Russian: "Тема", English: "Theme"},
		{Key: "common.line_number", Russian: "Строка ", English: "Line "},
		{Key: "count.card", Russian: "карточка", English: "card", RussianFew: "карточки", RussianMany: "карточек", EnglishOther: "cards"},
		{Key: "count.vote", Russian: "голос", English: "vote", RussianFew: "голоса", RussianMany: "голосов", EnglishOther: "votes"},
		{Key: "count.kudos", Russian: "kudos", English: "kudos", RussianFew: "kudos", RussianMany: "kudos", EnglishOther: "kudos"},
		{Key: "common.password_changed_message", Russian: "Пароль изменён во время голосования. Ваши голоса учтены, но доголосовать в этом раунде нельзя.", English: "Your password changed during voting. Your votes still count, but you cannot cast more votes this round."},
		{Key: "email.activation.subject", Russian: "Активируйте аккаунт KudoRetro", English: "Activate your KudoRetro account"},
		{Key: "email.activation.intro", Russian: "Введите код, чтобы активировать аккаунт и задать пароль.", English: "Enter this code to activate your account and set a password."},
		{Key: "email.recovery.subject", Russian: "Восстановление пароля KudoRetro", English: "Reset your KudoRetro password"},
		{Key: "email.recovery.intro", Russian: "Введите код, чтобы задать новый пароль.", English: "Enter this code to set a new password."},
		{Key: "email.credential.expiry", Russian: "Код действует 24 часа:", English: "The code is valid for 24 hours:"},
		{Key: "email.credential.ignore", Russian: "Если вы не запрашивали это действие, проигнорируйте письмо.", English: "If you did not request this, ignore this email."},
		{Key: "email.continue", Russian: "Продолжить", English: "Continue"},
		{Key: "email.change.subject", Russian: "Подтвердите новый email KudoRetro", English: "Confirm your new KudoRetro email"},
		{Key: "email.change.intro", Russian: "Чтобы сменить email, перейдите по ссылке. Она действует один час и может быть использована один раз.", English: "To change your email, follow this link. It expires in one hour and can be used once."},
		{Key: "email.change.confirm", Russian: "Подтвердить новый email", English: "Confirm new email"},
		{Key: "email.change.ignore", Russian: "Если вы не запрашивали смену адреса, проигнорируйте письмо.", English: "If you did not request this change, ignore this email."},
		{Key: "email.changed.subject", Russian: "Email аккаунта KudoRetro изменён", English: "Your KudoRetro email was changed"},
		{Key: "email.changed.body", Russian: "Email вашего аккаунта KudoRetro изменён на %s. Если это были не вы, обратитесь к администратору сервиса.", English: "Your KudoRetro account email was changed to %s. If you did not make this change, contact the service administrator."},
		{Key: "email.changed.html_before", Russian: "Email вашего аккаунта KudoRetro изменён на", English: "Your KudoRetro account email was changed to"},
		{Key: "email.changed.html_after", Russian: "Если это были не вы, обратитесь к администратору сервиса.", English: "If you did not make this change, contact the service administrator."},
		{Key: "common.create", Russian: "Создать", English: "Create"},
		{Key: "error.internal", Russian: "Внутренняя ошибка сервера", English: "Internal server error"},
		{Key: "error.unauthorized", Russian: "Требуется войти в аккаунт", English: "Unauthorized"},
		{Key: "error.discussion_finished_plain", Russian: "Обсуждение уже завершено", English: "Discussion has already finished"},
		{Key: "error.grouping_unavailable", Russian: "Группировка недоступна", English: "Grouping is not available"},
		{Key: "error.not_found_plain", Russian: "Не найдено", English: "Not found"},
		{Key: "error.reaction_unavailable_plain", Russian: "Реакция недоступна", English: "Reaction is unavailable"},
	}
	catalogByKey = func() map[string]Entry {
		entries := make(map[string]Entry, len(Catalog))
		for _, entry := range Catalog {
			entries[entry.Key] = entry
		}
		return entries
	}()
)

func Text(language, key string) string {
	entry, ok := catalogByKey[key]
	if !ok {
		panic("web: unknown translation key: " + key)
	}
	if language == string(languageEnglish) {
		return entry.English
	}
	return entry.Russian
}

func Plural(language, key string, count int) string {
	entry, ok := catalogByKey[key]
	if !ok {
		panic("web: unknown plural translation key: " + key)
	}
	if language == string(languageEnglish) {
		if count == 1 {
			return entry.English
		}
		return entry.EnglishOther
	}
	lastTwo, last := count%100, count%10
	if lastTwo >= 11 && lastTwo <= 14 {
		return entry.RussianMany
	}
	switch {
	case last == 1:
		return entry.Russian
	case last >= 2 && last <= 4:
		return entry.RussianFew
	default:
		return entry.RussianMany
	}
}

func TranslateTemplate(source, language string) string {
	if language != string(languageEnglish) {
		return source
	}
	entries := append([]Entry(nil), Catalog...)
	sort.Slice(entries, func(i, j int) bool { return len(entries[i].Russian) > len(entries[j].Russian) })
	replacerPairs := make([]string, 0, len(entries)*2)
	for _, entry := range entries {
		if entry.Russian == "" || entry.Russian == entry.English {
			continue
		}
		replacerPairs = append(replacerPairs, entry.Russian, entry.English)
	}
	replacer := strings.NewReplacer(replacerPairs...)
	var output strings.Builder
	for source != "" {
		start := strings.Index(source, "{{")
		if start < 0 {
			output.WriteString(replacer.Replace(source))
			break
		}
		output.WriteString(replacer.Replace(source[:start]))
		source = source[start:]
		end := strings.Index(source, "}}")
		if end < 0 {
			output.WriteString(source)
			break
		}
		output.WriteString(source[:end+2])
		source = source[end+2:]
	}
	return output.String()
}

func TranslatePhrase(language, value string) string {
	if language != string(languageEnglish) {
		return value
	}
	for _, entry := range Catalog {
		if entry.Russian == value {
			return entry.English
		}
	}
	return TranslateTemplate(value, language)
}
