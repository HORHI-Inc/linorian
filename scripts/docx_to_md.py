# -*- coding: utf-8 -*-
"""Конвертер .docx -> .md для документов проекта LINORIAN.

Поддерживает: заголовки Heading 1/2, абзацы с жирным текстом, списки
(List Bullet, List Number), блоки Code, таблицы 1x1 (врезки) и таблицы
с шапкой (2+ столбцов).

    python scripts/docx_to_md.py <input.docx> <output.md>
"""
import sys

from docx import Document
from docx.table import Table
from docx.text.paragraph import Paragraph


def iter_blocks(document):
    body = document.element.body
    for child in body.iterchildren():
        tag = child.tag.split('}')[-1]
        if tag == 'p':
            yield Paragraph(child, document)
        elif tag == 'tbl':
            yield Table(child, document)


def runs_to_md(paragraph):
    parts = []
    for run in paragraph.runs:
        text = run.text
        if not text:
            continue
        if run.bold and text.strip():
            parts.append('**%s**' % text)
        elif run.italic and text.strip():
            parts.append('*%s*' % text)
        else:
            parts.append(text)
    return ''.join(parts).strip()


def cell_text(cell):
    return ' '.join(cell.text.split())


def table_to_md(table):
    rows = [[cell_text(c) for c in row.cells] for row in table.rows]
    if not rows:
        return []
    if len(table.columns) == 1:
        lines = []
        for row in table.rows:
            paragraphs = [p.text.strip() for p in row.cells[0].paragraphs if p.text.strip()]
            if not paragraphs:
                continue
            label = paragraphs[0]
            rest = ' '.join(paragraphs[1:])
            if rest and len(label) <= 60:
                lines.append('> **%s.** %s' % (label, rest))
            elif rest:
                lines.append('> **%s**' % label)
                lines.append('>')
                lines.append('> %s' % rest)
            else:
                lines.append('> %s' % label)
        return [''] + lines + ['']
    width = len(rows[0])
    lines = ['', '| ' + ' | '.join(rows[0]) + ' |',
             '|' + '|'.join(['---'] * width) + '|']
    for row in rows[1:]:
        cells = row + [''] * (width - len(row))
        lines.append('| ' + ' | '.join(cells[:width]) + ' |')
    lines.append('')
    return lines


def convert(path, out_path):
    document = Document(path)
    out = []
    code_buffer = []
    list_number = 0

    def flush_code():
        if code_buffer:
            out.append('')
            out.append('```sql')
            out.extend(code_buffer)
            out.append('```')
            out.append('')
            del code_buffer[:]

    for block in iter_blocks(document):
        if isinstance(block, Table):
            flush_code()
            list_number = 0
            out.extend(table_to_md(block))
            continue

        style = block.style.name if block.style is not None else ''
        text = runs_to_md(block)

        if style == 'Code':
            code_buffer.append(block.text.rstrip())
            continue
        flush_code()

        if not text:
            continue

        if style in ('Heading 1', 'Title'):
            list_number = 0
            out.extend(['', '# ' + text, ''])
        elif style == 'Heading 2':
            list_number = 0
            out.extend(['', '## ' + text, ''])
        elif style == 'Heading 3':
            list_number = 0
            out.extend(['', '### ' + text, ''])
        elif style == 'List Bullet':
            list_number = 0
            out.append('- ' + text)
        elif style == 'List Number':
            list_number += 1
            out.append('%d. %s' % (list_number, text))
        else:
            list_number = 0
            out.extend([text, ''])

    flush_code()

    result = '\n'.join(out)
    while '\n\n\n' in result:
        result = result.replace('\n\n\n', '\n\n')
    with open(out_path, 'w', encoding='utf-8', newline='\n') as handle:
        handle.write(result.strip() + '\n')
    print('written: %s' % out_path)


if __name__ == '__main__':
    convert(sys.argv[1], sys.argv[2])
