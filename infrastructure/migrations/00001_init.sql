-- +goose Up
-- Общие служебные объекты схемы. Прикладные таблицы модулей появляются
-- в собственных миграциях, эта миграция задаёт только общий фундамент.

-- Триггерная функция: обновляет updated_at строки при UPDATE.
-- goose по умолчанию делит файл по ';', а тело функции содержит ';',
-- поэтому нужны StatementBegin/StatementEnd.
-- +goose StatementBegin
CREATE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

COMMENT ON FUNCTION set_updated_at() IS
    'Триггер updated_at для таблиц LINORIAN: проставляет момент изменения строки.';

-- +goose Down
DROP FUNCTION IF EXISTS set_updated_at();
