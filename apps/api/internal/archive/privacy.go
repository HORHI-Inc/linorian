package archive

import "github.com/google/uuid"

// livingStatusLiving — статус, при котором персона считается живой и скрыта от
// всех, кроме tree_admin.
const livingStatusLiving = "living"

// excludeLiving убирает из архива живых персон и всё, что существует только
// благодаря им:
//
//   - персоны со статусом living;
//   - их имена;
//   - связи родитель–ребёнок, где живой — один из участников;
//   - участия живых в союзах и событиях;
//   - союзы, у которых были участники и не осталось ни одного видимого:
//     пустой союз всё равно выдавал бы факт брака живого человека;
//   - события, где живые были единственными участниками (событие без
//     участников остаётся: оно ни к кому не привязано);
//   - даты, на которые после сокращения никто не ссылается: дата рождения
//     живого человека не должна уходить в архив отдельной строкой.
//
// Архив остаётся целостным для импорта: ссылок на удалённые сущности не
// остаётся. Исходный архив не меняется — возвращается копия с новыми срезами.
func excludeLiving(a Archive) Archive {
	hidden := make(map[uuid.UUID]struct{})
	for _, person := range a.Persons {
		if person.LivingStatus == livingStatusLiving {
			hidden[person.ID] = struct{}{}
		}
	}
	if len(hidden) == 0 {
		return a
	}

	out := a

	out.Persons = make([]Person, 0, len(a.Persons)-len(hidden))
	for _, person := range a.Persons {
		if !isHidden(hidden, person.ID) {
			out.Persons = append(out.Persons, person)
		}
	}

	out.Names = make([]Name, 0, len(a.Names))
	for _, name := range a.Names {
		if !isHidden(hidden, name.PersonID) {
			out.Names = append(out.Names, name)
		}
	}

	out.Partners = make([]Partner, 0, len(a.Partners))
	for _, partner := range a.Partners {
		if !isHidden(hidden, partner.PersonID) {
			out.Partners = append(out.Partners, partner)
		}
	}
	out.Unions = excludeEmptyUnions(a.Unions, a.Partners, out.Partners)

	out.Links = make([]Link, 0, len(a.Links))
	for _, link := range a.Links {
		if isHidden(hidden, link.ParentID) || isHidden(hidden, link.ChildID) {
			continue
		}
		out.Links = append(out.Links, link)
	}

	out.Participants = make([]Participant, 0, len(a.Participants))
	for _, participant := range a.Participants {
		if !isHidden(hidden, participant.PersonID) {
			out.Participants = append(out.Participants, participant)
		}
	}
	out.Events = excludeEmptyEvents(a.Events, a.Participants, out.Participants)

	out.Dates = referencedDates(a.Dates, out)
	return out
}

// isHidden сообщает, скрыта ли персона.
func isHidden(hidden map[uuid.UUID]struct{}, id uuid.UUID) bool {
	_, ok := hidden[id]
	return ok
}

// countPartners считает участников по союзам.
func countPartners(partners []Partner) map[uuid.UUID]int {
	counts := make(map[uuid.UUID]int, len(partners))
	for _, partner := range partners {
		counts[partner.UnionID]++
	}
	return counts
}

// countParticipants считает участников по событиям.
func countParticipants(participants []Participant) map[uuid.UUID]int {
	counts := make(map[uuid.UUID]int, len(participants))
	for _, participant := range participants {
		counts[participant.EventID]++
	}
	return counts
}

// excludeEmptyUnions убирает союзы, которые потеряли всех участников: до
// фильтрации участники были, после — ни одного. Союзы без участников в
// исходном снимке остаются как были: они не связаны с живыми персонами.
func excludeEmptyUnions(unions []Union, partnersBefore, partnersAfter []Partner) []Union {
	before := countPartners(partnersBefore)
	after := countPartners(partnersAfter)
	kept := make([]Union, 0, len(unions))
	for _, union := range unions {
		if before[union.ID] > 0 && after[union.ID] == 0 {
			continue
		}
		kept = append(kept, union)
	}
	return kept
}

// excludeEmptyEvents убирает события, где живые были единственными
// участниками. Событие без участников не привязано к живым и остаётся.
func excludeEmptyEvents(events []Event, participantsBefore, participantsAfter []Participant) []Event {
	before := countParticipants(participantsBefore)
	after := countParticipants(participantsAfter)
	kept := make([]Event, 0, len(events))
	for _, event := range events {
		if before[event.ID] > 0 && after[event.ID] == 0 {
			continue
		}
		kept = append(kept, event)
	}
	return kept
}

// referencedDates оставляет только даты, на которые ссылаются персоны, союзы и
// события сокращённого архива. Порядок дат сохраняется.
func referencedDates(dates []Date, a Archive) []Date {
	referenced := make(map[uuid.UUID]struct{}, len(dates))
	add := func(id *uuid.UUID) {
		if id != nil {
			referenced[*id] = struct{}{}
		}
	}
	for _, person := range a.Persons {
		add(person.BirthDateID)
		add(person.DeathDateID)
	}
	for _, union := range a.Unions {
		add(union.StartDateID)
		add(union.EndDateID)
	}
	for _, event := range a.Events {
		add(event.DateID)
	}

	kept := make([]Date, 0, len(referenced))
	for _, date := range dates {
		if _, ok := referenced[date.ID]; ok {
			kept = append(kept, date)
		}
	}
	return kept
}
