package asks

import "testing"

func TestActionCompatibility(t *testing.T) {
	for _, tc := range []struct {
		q     Ask
		index int
		want  string
	}{
		{Ask{Kind: "handoff", Options: []string{"На ревью", "Назад", "Отложить"}}, 1, "edit"},
		{Ask{Kind: "handoff", Log: "gate.log", Options: []string{"Назад", "На ревью", "Отложить"}}, 1, "override"},
		{Ask{Kind: "dispute", Options: []string{"Первая позиция", "Вторая позиция", "Повтор", "Отмена"}}, 0, "accept_writer"},
		{Ask{Kind: "dispute", Actions: []string{"accept_reviewer", "accept_writer"}, Options: []string{"Первая позиция", "Вторая позиция"}}, 0, "accept_reviewer"},
		{Ask{Kind: "writer", Options: []string{"Отменить задачу"}}, 0, ""},
	} {
		if got := tc.q.Action(tc.q.Options[tc.index]); got != tc.want {
			t.Errorf("%s: получили %q, нужно %q", tc.q.Kind, got, tc.want)
		}
	}
}
