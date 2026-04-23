package graph

import (
	"github.com/kmsoft/cloud-kmsoft-top/apps/km-wiki/server/internal/wiki"
)

type Node struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Type  string `json:"type"`
}

type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type Graph struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type Service struct {
	wiki *wiki.Service
}

func NewService(wikiSvc *wiki.Service) *Service {
	return &Service{wiki: wikiSvc}
}

func (s *Service) Build() (*Graph, error) {
	pages, err := s.wiki.GetAllPages()
	if err != nil {
		return nil, err
	}

	slugSet := make(map[string]bool)
	var nodes []Node
	for _, p := range pages {
		slugSet[p.Slug] = true
		nodes = append(nodes, Node{
			Slug:  p.Slug,
			Title: p.Title,
			Type:  p.Type,
		})
	}

	var edges []Edge
	for _, p := range pages {
		for _, link := range p.Links {
			if slugSet[link] {
				edges = append(edges, Edge{From: p.Slug, To: link})
			}
		}
	}

	if nodes == nil {
		nodes = []Node{}
	}
	if edges == nil {
		edges = []Edge{}
	}

	return &Graph{Nodes: nodes, Edges: edges}, nil
}
