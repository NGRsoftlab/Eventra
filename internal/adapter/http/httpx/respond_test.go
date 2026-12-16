package httpx

import "testing"

func TestContentDisposition(t *testing.T) {
	cases := []struct {
		name   string
		inline bool
		want   string
	}{
		{
			name: "report.txt",
			want: `attachment; filename="report.txt"; filename*=UTF-8''report.txt`,
		},
		{
			name:   "photo.JPG",
			inline: true,
			want:   `inline; filename="photo.JPG"; filename*=UTF-8''photo.JPG`,
		},
		{
			name: "отчёт 2026.txt",
			want: `attachment; filename="_____ 2026.txt"; filename*=UTF-8''%D0%BE%D1%82%D1%87%D1%91%D1%82%202026.txt`,
		},
		{
			name: `a"b\c.txt`,
			want: `attachment; filename="a_b_c.txt"; filename*=UTF-8''a%22b%5Cc.txt`,
		},
		{
			name: "bad\r\nname.txt",
			want: `attachment; filename="bad__name.txt"; filename*=UTF-8''bad%0D%0Aname.txt`,
		},
		{
			name: "",
			want: `attachment; filename="file"; filename*=UTF-8''`,
		},
		{
			name: "   ",
			want: `attachment; filename="file"; filename*=UTF-8''%20%20%20`,
		},
	}

	for _, testCase := range cases {
		got := ContentDisposition(testCase.name, testCase.inline)
		if got != testCase.want {
			t.Errorf("ContentDisposition(%q, %v) = %q, want %q", testCase.name, testCase.inline, got, testCase.want)
		}
	}
}
