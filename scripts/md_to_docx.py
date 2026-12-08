# -*- coding: utf-8 -*-
"""Сборка .docx из markdown-версии документа LINORIAN.

Поддерживает подмножество markdown, которое используется в ТЗ: заголовки
#..###, абзацы, **жирный**, `код`, *курсив*, ссылки [текст](путь), списки
(- и 1.), врезки (>), таблицы с шапкой и блоки кода.

    python scripts/md_to_docx.py <input.md> <output.docx>
"""
import re
import sys

from docx import Document
from docx.enum.text import WD_ALIGN_PARAGRAPH
from docx.shared import Pt, RGBColor, Cm

INLINE = re.compile(r'(\*\*.+?\*\*|`[^`]+`|\*[^*]+\*)')
LINK = re.compile(r'\[([^\]]+)\]\(([^)]+)\)')


def clean_text(text):
    """Убирает markdown-ссылки, оставляя текст (внешние URL — в скобках)."""
    def repl(match):
        label, url = match.group(1), match.group(2)
        if url.startswith(('http://', 'https://')):
            return '%s (%s)' % (label, url)
        return label

    return LINK.sub(repl, text)


def add_inline(paragraph, text):
    text = clean_text(text)
    for part in INLINE.split(text):
        if not part:
            continue
        if part.startswith('**') and part.endswith('**'):
            run = paragraph.add_run(part[2:-2])
            run.bold = True
        elif part.startswith('`') and part.endswith('`'):
            run = paragraph.add_run(part[1:-1])
            run.font.name = 'Consolas'
            run.font.size = Pt(9.5)
        elif part.startswith('*') and part.endswith('*') and len(part) > 2:
            run = paragraph.add_run(part[1:-1])
            run.italic = True
        else:
            paragraph.add_run(part)


def setup_document(document):
    style = document.styles['Normal']
    style.font.name = 'Calibri'
    style.font.size = Pt(10.5)
    style.paragraph_format.space_after = Pt(4)
    style.paragraph_format.line_spacing = 1.1

    for name, size in (('Heading 1', 16), ('Heading 2', 13), ('Heading 3', 11.5)):
        heading = document.styles[name]
        heading.font.name = 'Calibri'
        heading.font.size = Pt(size)
        heading.font.bold = True
        heading.font.color.rgb = RGBColor(0x1A, 0x1A, 0x1A)
        heading.paragraph_format.space_before = Pt(14 if name == 'Heading 1' else 10)
        heading.paragraph_format.space_after = Pt(6)

    code = document.styles.add_style('Code Block', 1)
    code.font.name = 'Consolas'
    code.font.size = Pt(9)
    code.paragraph_format.space_after = Pt(2)

    section = document.sections[0]
    section.left_margin = Cm(2.2)
    section.right_margin = Cm(2.0)
    section.top_margin = Cm(2.0)
    section.bottom_margin = Cm(2.0)


def is_table_separator(line):
    return bool(re.match(r'^\|[\s:\-|]+\|$', line.strip()))


def parse_row(line):
    cells = line.strip().strip('|').split('|')
    return [cell.strip() for cell in cells]


def add_table(document, rows):
    table = document.add_table(rows=len(rows), cols=len(rows[0]))
    table.style = 'Table Grid'
    table.autofit = True
    for r, row in enumerate(rows):
        for c, value in enumerate(row):
            if c >= len(rows[0]):
                break
            cell = table.cell(r, c)
            cell.text = ''
            paragraph = cell.paragraphs[0]
            add_inline(paragraph, value)
            for run in paragraph.runs:
                run.font.size = Pt(9.5)
                if r == 0:
                    run.bold = True


def convert(source, target):
    with open(source, 'r', encoding='utf-8') as handle:
        lines = handle.read().splitlines()

    document = Document()
    setup_document(document)

    first_heading = True
    index = 0
    while index < len(lines):
        line = lines[index]
        stripped = line.strip()

        if not stripped:
            index += 1
            continue

        if stripped.startswith('```'):
            block = []
            index += 1
            while index < len(lines) and not lines[index].strip().startswith('```'):
                block.append(lines[index])
                index += 1
            index += 1
            for code_line in block:
                paragraph = document.add_paragraph(style='Code Block')
                paragraph.add_run(code_line)
            continue

        if stripped.startswith('#'):
            level = len(stripped) - len(stripped.lstrip('#'))
            text = stripped[level:].strip()
            if first_heading and level == 1:
                paragraph = document.add_paragraph()
                run = paragraph.add_run(clean_text(text))
                run.bold = True
                run.font.size = Pt(22)
                paragraph.alignment = WD_ALIGN_PARAGRAPH.LEFT
                first_heading = False
            else:
                add_inline(document.add_heading(level=min(level, 3)), text)
            index += 1
            continue

        if stripped.startswith('|') and index + 1 < len(lines) and is_table_separator(lines[index + 1]):
            rows = [parse_row(stripped)]
            index += 2
            while index < len(lines) and lines[index].strip().startswith('|'):
                rows.append(parse_row(lines[index]))
                index += 1
            add_table(document, rows)
            continue

        if stripped.startswith(('- ', '* ')):
            paragraph = document.add_paragraph(style='List Bullet')
            add_inline(paragraph, stripped[2:])
            index += 1
            continue

        if re.match(r'^\d+\.\s', stripped):
            # Нумерацию сохраняем текстом: автонумерация Word продолжает счёт
            # между разными списками документа.
            paragraph = document.add_paragraph()
            paragraph.paragraph_format.left_indent = Cm(0.8)
            paragraph.paragraph_format.first_line_indent = Cm(-0.4)
            paragraph.paragraph_format.space_after = Pt(2)
            add_inline(paragraph, stripped)
            index += 1
            continue

        if stripped.startswith('>'):
            paragraph = document.add_paragraph()
            paragraph.paragraph_format.left_indent = Cm(0.8)
            paragraph.paragraph_format.space_before = Pt(4)
            add_inline(paragraph, stripped.lstrip('> ').strip())
            index += 1
            continue

        paragraph = document.add_paragraph()
        add_inline(paragraph, stripped)
        index += 1

    props = document.core_properties
    props.title = 'GKMS LINORIAN — Архитектурная концепция и техническое задание'
    props.subject = 'Техническое задание LINORIAN'
    props.author = 'HORHI'
    props.comments = 'Собрано из markdown-версии скриптом scripts/md_to_docx.py'

    document.save(target)
    print('written: %s' % target)


if __name__ == '__main__':
    convert(sys.argv[1], sys.argv[2])
